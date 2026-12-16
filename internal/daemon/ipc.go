package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/crmne/hyprmoncfg/internal/apply"
	"github.com/crmne/hyprmoncfg/internal/appstatus"
	"github.com/crmne/hyprmoncfg/internal/buildinfo"
	"github.com/crmne/hyprmoncfg/internal/config"
	"github.com/crmne/hyprmoncfg/internal/hypr"
	"github.com/crmne/hyprmoncfg/internal/ipc"
	"github.com/crmne/hyprmoncfg/internal/lid"
	"github.com/crmne/hyprmoncfg/internal/profile"
	"github.com/crmne/hyprmoncfg/internal/profileio"
)

type pendingTransaction struct {
	id           string
	owner        string
	requested    profile.Profile
	profile      profile.Profile
	snapshot     apply.RevertState
	deadline     time.Time
	monitorSet   string
	saveOnCommit bool
	wasManual    bool
	timer        *time.Timer
}

func (s *Service) Status() (appstatus.Document, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	profiles, err := s.store.List()
	if err != nil {
		return appstatus.Document{}, err
	}
	monitors, rules, err := s.queryHardwareSnapshot(ctx)
	if err != nil {
		return appstatus.Document{}, err
	}
	document := appstatus.Build(buildinfo.Version, true, profiles, monitors, rules, s.matchOptions())
	document.Daemon.Unmanaged = !config.IsManaged(s.cfg.ConfigDir)
	document.Daemon.RenameSupported = true
	document.Daemon.PrioritySupported = true
	if s.cfg.WatchOrientation != nil {
		document.Rotation = s.rotation.status()
	}
	if steps := s.fallbacks.describe(monitors); steps != nil {
		for i := range document.Monitors {
			if step, ok := steps[document.Monitors[i].Name]; ok {
				document.Monitors[i].Fallback = &appstatus.MonitorFallback{Reason: step.Reason, Running: step.Running}
			}
		}
	}
	if manual, ok := s.manualOverride(profile.MonitorSetHash(monitors)); ok {
		document.Daemon.ProfileOverride = manual.Name
	}
	s.pendingMu.Lock()
	if pending := s.pending; pending != nil {
		document.Daemon.Preview = &appstatus.PreviewReference{
			TransactionID: pending.id,
			Reclaimable:   pending.owner == "",
			ProfileName:   pending.profile.Name,
			Deadline:      pending.deadline,
			SaveOnCommit:  pending.saveOnCommit,
			Profile:       pending.profile,
		}
	}
	s.pendingMu.Unlock()
	return document, nil
}

func (s *Service) EditorState() (appstatus.EditorDocument, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	profiles, err := s.store.List()
	if err != nil {
		return appstatus.EditorDocument{}, err
	}
	monitors, rules, err := s.queryHardwareSnapshot(ctx)
	if err != nil {
		return appstatus.EditorDocument{}, err
	}
	return appstatus.BuildEditorWith(profiles, monitors, rules, s.editorRotation()), nil
}

// Read workspace rules between two bounded hardware reads. A dock change in
// that interval must not combine the old output keys with the new workspaces.
// Clients also fence responses against their own observed topology generation:
// this equality check cannot detect an unobserved change away and back again.
func (s *Service) queryHardwareSnapshot(ctx context.Context) ([]hypr.Monitor, []hypr.WorkspaceRule, error) {
	before, err := s.queryMonitors(ctx)
	if err != nil {
		return nil, nil, err
	}
	rules, err := s.queryWorkspaceRules(ctx)
	if err != nil {
		return nil, nil, err
	}
	after, err := s.queryMonitors(ctx)
	if err != nil {
		return nil, nil, err
	}
	if appstatus.HardwareSnapshotHash(before) != appstatus.HardwareSnapshotHash(after) {
		return nil, nil, fmt.Errorf("%w (hardware changed during snapshot)", ipc.ErrCompositorBusy)
	}
	return after, rules, nil
}

func (s *Service) EditProfile(params ipc.EditParams) (appstatus.EditorDraft, error) {
	// Read the output first: the edit can change the draft's outputs in place.
	before, hadOutput := params.Profile.OutputByKey(params.Edit.OutputKey)
	edited, err := profile.ApplyEditorEdit(params.Profile, params.Edit)
	if err != nil {
		return appstatus.EditorDraft{}, err
	}
	if after, ok := edited.OutputByKey(params.Edit.OutputKey); hadOutput && ok &&
		profile.TakesPositionAsUpright(before.RotationAuto, before.Transform, after) {
		s.calibrateForAuto()
	}
	return appstatus.BuildEditorDraft(edited), nil
}

// Manage hands monitor configuration to hyprmoncfg: Omarchy's watcher steps
// aside, automatic switching resumes, and the next apply puts the include back.
func (s *Service) Manage() error {
	if err := config.SetManaged(s.cfg.ConfigDir, true); err != nil {
		return err
	}
	if s.cfg.ClaimWatcher != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		s.cfg.ClaimWatcher(ctx)
		cancel()
	}
	s.writeMu.Lock()
	s.rejected = nil
	s.writeMu.Unlock()
	s.cfg.Logf("monitor management on")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.applyBest(ctx); err != nil && !errors.Is(err, errDisplaysSleeping) {
		s.cfg.Logf("could not apply a profile after turning management on: %v", err)
	}
	s.signalChange()
	return nil
}

// Unmanage hands it back to Hyprland: automatic switching stops, the include
// comes out so the user's own monitor config has the last word again, and
// Omarchy's watcher resumes.
//
// The order matters. Recording the choice first means an apply racing this call
// bails out; taking the write lock afterwards waits for one already running.
// Removing the include while an apply could still land would just see it added
// straight back.
func (s *Service) Unmanage() error {
	if err := config.SetManaged(s.cfg.ConfigDir, false); err != nil {
		return err
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s.pendingMu.Lock()
	pending := s.pending
	s.pendingMu.Unlock()
	if pending != nil {
		if err := s.restorePending(pending); err != nil {
			return err
		}
	}
	s.applied = nil
	s.lastProfile = profile.Profile{}
	s.lastMonitorSet = ""

	if resolved, err := s.resolveHyprConfig(ctx); err != nil {
		s.cfg.Logf("could not resolve the Hyprland config: %v", err)
	} else {
		result, err := config.RemoveInclude(resolved.RootPath, resolved.Format)
		switch {
		case err != nil:
			s.cfg.Logf("could not remove hyprmoncfg's include from %s: %v", resolved.RootPath, err)
		case result.ReadOnly:
			s.cfg.Logf("%s is read-only, so its hyprmoncfg include is yours to remove", resolved.RootPath)
		case result.Removed:
			s.cfg.Logf("removed hyprmoncfg's include from %s", resolved.RootPath)
		}
	}

	if err := s.cfg.WakeConfig.Release(); err != nil {
		s.cfg.Logf("could not remove hyprmoncfg's Omarchy wake settings: %v", err)
	}
	if s.cfg.ReleaseWatcher != nil {
		if err := s.cfg.ReleaseWatcher(ctx); err != nil {
			s.cfg.Logf("could not restore Omarchy monitor watcher: %v", err)
		}
	}
	// Hyprland is still running the layout it already loaded, so without this
	// the hand-back does not show up until something else triggers a reload.
	if err := s.client.Reload(ctx); err != nil {
		s.cfg.Logf("could not reload Hyprland: %v", err)
	}

	s.cfg.Logf("monitor management off")
	s.signalChange()
	return nil
}

// SetProfileAuto separates ownership of display configuration from profile
// choice. The daemon remains the monitor manager in both modes: automatic mode
// picks the best hardware match, while manual mode pins the exact saved profile
// currently on screen until the connected monitor set changes.
func (s *Service) SetProfileAuto(params ipc.ProfileAutoParams) error {
	s.pendingMu.Lock()
	previewActive := s.pending != nil
	s.pendingMu.Unlock()
	if previewActive {
		return errors.New("finish the active preview before changing profile selection mode")
	}

	if params.Enabled {
		s.writeMu.Lock()
		s.clearManualOverride()
		s.applied = nil
		// Turning automatic selection on is an explicit request for it, as
		// Manage is: try the rejected layout again.
		s.rejected = nil
		s.writeMu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.applyBest(ctx); err != nil && !errors.Is(err, errDisplaysSleeping) {
			return err
		}
		s.cfg.Logf("automatic profile selection on")
		s.signalChange()
		return nil
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	profiles, err := s.store.List()
	if err != nil {
		return err
	}
	monitors, err := s.queryMonitors(ctx)
	if err != nil {
		return err
	}
	rules, err := s.queryWorkspaceRules(ctx)
	if err != nil {
		return err
	}
	active, ok := profile.OrientedExactStateMatch(profiles, monitors, rules, s.rotation.turn())
	if !ok {
		return errors.New("save or select a profile before turning automatic selection off")
	}
	s.setManualOverride(profile.MonitorSetHash(monitors), active)
	s.applied = rememberApplied(s.bindModelMatches(active, monitors, profiles), monitors)
	s.lastProfile, s.lastMonitorSet = active, profile.MonitorSetHash(monitors)
	s.lastLidState = s.lidState.Load()
	s.cfg.Logf("automatic profile selection off; pinned %q for this monitor set", active.Name)
	s.signalChange()
	return nil
}

func (s *Service) Preview(owner string, params ipc.PreviewParams) (ipc.Transaction, error) {
	target, err := s.resolvePreviewProfile(params)
	if err != nil {
		return ipc.Transaction{}, err
	}
	timeout := time.Duration(params.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = apply.DefaultPreviewTimeout
	}
	if timeout > 24*time.Hour {
		timeout = 24 * time.Hour
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.pendingMu.Lock()
	if s.pending != nil {
		activeOwner := s.pending.owner
		s.pendingMu.Unlock()
		return ipc.Transaction{}, fmt.Errorf("another interactive preview is active (%s)", activeOwner)
	}
	s.pendingMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	monitors, err := s.queryMonitors(ctx)
	if err != nil {
		return ipc.Transaction{}, err
	}
	// The request stays as asked, so saving it on commit never records the
	// stand-in unit; only the applied layout moves onto it.
	effective := s.bindModelMatches(target, monitors, nil)
	if state, stateErr := lid.ReadState(ctx); stateErr == nil && state == lid.Closed {
		effective, _ = profile.ApplyClosedLidPolicy(effective, monitors)
	}
	// A preview of an upright layout on a turned device keeps the turn.
	effective = profile.Oriented(effective, s.rotation.turn())
	snapshot, err := s.engine.Apply(ctx, effective, monitors, apply.ApplyModeInteractive)
	if err != nil {
		return ipc.Transaction{}, applyQueryError(err)
	}

	id, err := transactionID()
	if err != nil {
		revertCtx, revertCancel := context.WithTimeout(context.Background(), 8*time.Second)
		_ = s.engine.Revert(revertCtx, snapshot)
		revertCancel()
		return ipc.Transaction{}, err
	}
	monitorSet := profile.MonitorSetHash(monitors)
	_, wasManual := s.manualOverride(monitorSet)
	deadline := time.Now().Add(timeout)
	pending := &pendingTransaction{
		id:           id,
		owner:        owner,
		requested:    target,
		profile:      effective,
		snapshot:     snapshot,
		deadline:     deadline,
		monitorSet:   monitorSet,
		saveOnCommit: params.SaveOnCommit,
		wasManual:    wasManual,
	}
	s.pendingMu.Lock()
	s.pending = pending
	pending.timer = time.AfterFunc(timeout, func() { s.expirePreview(id) })
	s.pendingMu.Unlock()

	s.cfg.Logf("previewing profile %q for %s", effective.Name, timeout)
	s.signalChange()
	return ipc.Transaction{ID: id, Profile: effective, Deadline: deadline}, nil
}

func (s *Service) Confirm(owner string, params ipc.TransactionParams) error {
	return s.commitPreview(owner, params.TransactionID, false)
}

func (s *Service) Commit(owner string, params ipc.CommitParams) error {
	return s.commitPreview(owner, params.TransactionID, params.Save)
}

func (s *Service) commitPreview(owner string, transactionID string, save bool) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	pending, err := s.ownedPending(owner, transactionID)
	if err != nil {
		return err
	}
	if !time.Now().Before(pending.deadline) {
		return errors.Join(ipc.ErrTransactionUnavailable, s.restorePending(pending))
	}
	if save || pending.saveOnCommit {
		if err := profileio.SaveWithSidecars(s.store, pending.requested); err != nil {
			return err
		}
	}
	s.clearPending(pending.id)
	// A layout someone confirmed by hand is a request for exactly those
	// settings, so give any stepped-down display another chance at them.
	s.fallbacks.reset()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.engine.PostApply(ctx, pending.profile); err != nil {
		s.cfg.Logf("post apply for %q failed: %v", pending.profile.Name, err)
	}
	// Activating a saved profile is an explicit manual choice. Saving an edit,
	// however, must preserve the selection mode from before the preview: an
	// automatic setup stays automatic, while an already pinned profile keeps
	// its pin updated to the newly saved layout. Doing this here keeps save and
	// selection-mode changes atomic even if the panel is rebuilt mid-preview.
	// The pin is the profile that was asked for. Lid and rotation adjust it
	// again on every apply, and a turned layout pinned as is would be turned
	// twice.
	if !pending.saveOnCommit || pending.wasManual {
		s.setManualOverride(pending.monitorSet, pending.requested)
	} else {
		s.clearManualOverride()
	}
	s.rejected = nil
	// Record what the confirmed profile left on screen, so the next automatic
	// pass recognizes the current state instead of applying it a second time.
	if monitors, err := s.queryMonitors(ctx); err != nil {
		s.applied = nil
		s.cfg.Logf("refresh monitors after confirm failed: %v", err)
	} else {
		s.applied = rememberApplied(pending.profile, monitors)
	}
	s.cfg.Logf("kept profile preview %q", pending.profile.Name)
	s.lastProfile, s.lastMonitorSet = pending.requested, pending.monitorSet
	s.lastLidState = s.lidState.Load()
	s.signalChange()
	return nil
}

func (s *Service) Revert(owner string, params ipc.TransactionParams) error {
	return s.revertOwned(owner, params.TransactionID)
}

func (s *Service) Save(params ipc.SaveParams) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := profileio.SaveWithSidecars(s.store, params.Profile); err != nil {
		return err
	}
	s.signalChange()
	return nil
}

func (s *Service) Delete(params ipc.DeleteParams) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if strings.TrimSpace(params.Name) == "" {
		return errors.New("profile name is required")
	}
	if err := s.store.Delete(params.Name); err != nil {
		return err
	}
	s.signalChange()
	return nil
}

func (s *Service) SetPriority(params ipc.PriorityParams) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.pendingMu.Lock()
	preview := s.pending != nil
	s.pendingMu.Unlock()
	if preview {
		return fmt.Errorf("finish the preview before changing priority: %w", errPreviewActive)
	}
	if err := s.store.SetPriority(params.Name, params.Priority); err != nil {
		return err
	}
	s.signalChange()
	return nil
}

// Rename gives a saved profile a new name. Everything that remembers the old
// name follows it, so the next reconcile still sees the layout it applied and
// neither reapplies it nor runs its post-apply command.
func (s *Service) Rename(params ipc.RenameParams) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.pendingMu.Lock()
	preview := s.pending != nil
	s.pendingMu.Unlock()
	if preview {
		return fmt.Errorf("finish the preview before renaming a profile: %w", errPreviewActive)
	}
	if s.cfg.ForcedProfile != "" && s.store.SameFiles(s.cfg.ForcedProfile, params.Name) {
		return fmt.Errorf("hyprmoncfgd was started with --profile %q; change that first", s.cfg.ForcedProfile)
	}
	renamed, err := s.store.Rename(params.Name, params.NewName)
	if err != nil {
		return err
	}
	follows := func(name string) bool { return name != "" && s.store.SameFiles(name, params.Name) }
	if follows(s.lastProfile.Name) {
		s.lastProfile.Name = renamed.Name
	}
	if s.applied != nil && follows(s.applied.requested.Name) {
		s.applied.requested.Name, s.applied.live.Name = renamed.Name, renamed.Name
	}
	if s.rejected != nil && follows(s.rejected.requested.Name) {
		s.rejected.requested.Name = renamed.Name
	}
	s.manualMu.Lock()
	if follows(s.manualProfile.Name) {
		s.manualProfile.Name = renamed.Name
	}
	s.manualMu.Unlock()
	s.signalChange()
	return nil
}

func (s *Service) Disconnect(owner string) {
	s.pendingMu.Lock()
	pending := s.pending
	if pending == nil || pending.owner != owner {
		s.pendingMu.Unlock()
		return
	}
	// A monitor profile can rebuild Omarchy's per-screen bar components. That
	// destroys the initiating socket even though the person is still looking at
	// the changed layout. Leave the safety timer armed and make the transaction
	// reclaimable by the replacement panel instead of reverting immediately.
	pending.owner = ""
	s.pendingMu.Unlock()
	s.cfg.Logf("profile preview %q is waiting for a replacement panel", pending.profile.Name)
	s.signalChange()
}

// Shutdown restores any unconfirmed layout before the daemon exits. Ordinary
// client disconnects can be a harmless bar rebuild, but once the daemon itself
// is going away there will be neither a replacement panel nor a safety timer.
func (s *Service) Shutdown() error {
	reverted, err := s.revertPending("")
	if err != nil {
		return fmt.Errorf("restore unconfirmed profile during shutdown: %w", err)
	}
	if reverted {
		s.cfg.Logf("restored unconfirmed profile during shutdown")
	}
	return nil
}

func (s *Service) resolvePreviewProfile(params ipc.PreviewParams) (profile.Profile, error) {
	if params.Profile != nil {
		target := *params.Profile
		target.Normalize()
		if err := target.Validate(); err != nil {
			return profile.Profile{}, err
		}
		return target, nil
	}
	if strings.TrimSpace(params.ProfileName) == "" {
		return profile.Profile{}, errors.New("preview requires profile or profile_name")
	}
	return s.store.Load(params.ProfileName)
}

func (s *Service) ownedPending(owner string, id string) (*pendingTransaction, error) {
	reclaimed := false
	defer func() {
		// Observers were told the preview was theirs to adopt. Tell them it is
		// not any more, or they keep offering a Keep the daemon will refuse.
		if reclaimed {
			s.signalChange()
		}
	}()
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if s.pending == nil {
		return nil, ipc.ErrTransactionUnavailable
	}
	if s.pending.id != id {
		return nil, fmt.Errorf("%w: unknown transaction %q", ipc.ErrTransactionUnavailable, id)
	}
	if s.pending.owner == "" {
		s.pending.owner = owner
		reclaimed = true
		s.cfg.Logf("profile preview %q reclaimed by replacement client", s.pending.profile.Name)
	}
	if s.pending.owner != owner {
		return nil, errors.New("interactive preview belongs to another client")
	}
	return s.pending, nil
}

func (s *Service) clearPending(id string) {
	s.pendingMu.Lock()
	if s.pending != nil && s.pending.id == id {
		if s.pending.timer != nil {
			s.pending.timer.Stop()
		}
		s.pending = nil
	}
	s.pendingMu.Unlock()
}

func (s *Service) revertOwned(owner string, id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	pending, err := s.ownedPending(owner, id)
	if err != nil {
		return err
	}
	return s.restorePending(pending)
}

// The safety timer and shutdown belong to the daemon, not to a connection
// which may have been replaced since the preview started.
func (s *Service) revertPending(id string) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.pendingMu.Lock()
	pending := s.pending
	s.pendingMu.Unlock()
	if pending == nil || (id != "" && pending.id != id) {
		return false, nil
	}
	return true, s.restorePending(pending)
}

func (s *Service) restorePending(pending *pendingTransaction) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.engine.Revert(ctx, pending.snapshot); err != nil {
		return err
	}
	s.clearPending(pending.id)
	s.signalChange()
	return nil
}

func (s *Service) expirePreview(id string) {
	reverted, err := s.revertPending(id)
	if err != nil {
		s.cfg.Logf("auto-revert IPC preview: %v", err)
	} else if reverted {
		s.cfg.Logf("profile preview expired and was reverted")
	}
}

func transactionID() (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", fmt.Errorf("generate transaction id: %w", err)
	}
	return hex.EncodeToString(token[:]), nil
}
