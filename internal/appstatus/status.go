package appstatus

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"

	"github.com/crmne/hyprmoncfg/internal/hypr"
	"github.com/crmne/hyprmoncfg/internal/profile"
	"github.com/crmne/hyprmoncfg/internal/scaling"
)

const SchemaVersion = 1

// HardwareSnapshotHash identifies the output keys and their current connector
// bindings, including the paths used to distinguish otherwise identical panels.
// It deliberately excludes layout, focus and power state. This is an opaque
// equality token, not an event counter or a guarantee of an atomic snapshot.
func HardwareSnapshotHash(monitors []hypr.Monitor) string {
	type binding struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	bindings := make([]binding, 0, len(monitors))
	counts := hypr.MonitorMatchCounts(monitors)
	for _, monitor := range monitors {
		bindings = append(bindings, binding{hypr.MonitorOutputKey(monitor, counts), monitor.Name})
	}
	sort.Slice(bindings, func(i, j int) bool {
		if bindings[i].Key != bindings[j].Key {
			return bindings[i].Key < bindings[j].Key
		}
		return bindings[i].Name < bindings[j].Name
	})
	encoded, _ := json.Marshal(bindings) // Strings and slices cannot fail encoding.
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

type Document struct {
	MonitorSetHash     string            `json:"monitor_set_hash,omitempty"`
	SchemaVersion      int               `json:"schema_version"`
	Version            string            `json:"version"`
	Daemon             Daemon            `json:"daemon"`
	ActiveProfile      *ProfileReference `json:"active_profile"`
	RecommendedProfile *ProfileMatch     `json:"recommended_profile"`
	Profiles           []ProfileSummary  `json:"profiles"`
	Monitors           []MonitorSummary  `json:"monitors"`
	// WorkspacePlan describes explicit live workspace rules on connected,
	// independent displays. Shells combine it with compositor workspace state;
	// a moved workspace's actual location takes precedence over its assignment.
	// An absent field identifies an older daemon; an empty array is a known
	// empty plan. This is not a declaration of workspace-management ownership.
	WorkspacePlan []WorkspacePlan `json:"workspace_plan"`
	// PerDisplayWorkspaces is set while the active profile gives each display
	// workspaces of its own, so a bar can label them by slot: workspace 11 is
	// the second display's 1. Absent otherwise, and from older daemons.
	PerDisplayWorkspaces *PerDisplayWorkspaces `json:"per_display_workspaces,omitempty"`
	// Rotation reports the orientation sensor that turns built-in panels set
	// to rotate automatically. Absent means the daemon predates it or no
	// daemon is running.
	Rotation *Rotation `json:"rotation,omitempty"`
}

// Rotation is the live state of automatic rotation. Available means an
// accelerometer reports the orientation. Quarters is the turn applied now,
// counterclockwise like Hyprland transforms. Locked holds it. On a
// convertible, Paused means it is folded as a laptop, where panels stay
// upright. SensorUpright is the raw sensor quarter turn calibrated as zero.
// CalibrationSupported gates the additive calibrate operation on older daemons.
// SensorClaimPending means the sensor is present but polkit or the service has
// not let the daemon claim it yet, which the daemon keeps retrying.
type Rotation struct {
	CalibrationSupported bool   `json:"calibration_supported"`
	SensorClaimPending   bool   `json:"sensor_claim_pending,omitempty"`
	SensorUpright        int    `json:"sensor_upright"`
	Available            bool   `json:"available"`
	Orientation          string `json:"orientation,omitempty"`
	Quarters             int    `json:"quarters"`
	Locked               bool   `json:"locked"`
	Reversed             bool   `json:"reversed,omitempty"`
	TabletMode           bool   `json:"tablet_mode,omitempty"`
	Paused               bool   `json:"paused,omitempty"`
}

// UnavailableReason says why the panels cannot follow the sensor.
func (r Rotation) UnavailableReason() string {
	if r.SensorClaimPending {
		return "waiting for access to the orientation sensor, which only the active session can claim"
	}
	return "no orientation sensor: install iio-sensor-proxy on a device with an accelerometer"
}

type Daemon struct {
	Running bool `json:"running"`
	// Unmanaged reports that monitor configuration was handed back to Hyprland.
	// The zero value means managed, so a client that never sets it, or one too
	// old to know the field, reads as the behavior hyprmoncfg has always had.
	Unmanaged         bool `json:"unmanaged,omitempty"`
	PrioritySupported bool `json:"priority_supported,omitempty"`
	// RenameSupported gates rename_profile, which older daemons do not have.
	RenameSupported bool `json:"rename_supported,omitempty"`
	// ProfileOverride names the profile a person confirmed manually for the
	// current connected monitor set. Empty means automatic best-match selection.
	// The override is intentionally session-scoped and disappears when the
	// hardware set changes or the daemon restarts.
	ProfileOverride string `json:"profile_override,omitempty"`
	// Preview keeps an interactive display change discoverable while the bar is
	// rebuilt for the new monitor layout. A replacement panel can present the
	// same confirmation and reclaim the transaction before its deadline.
	Preview *PreviewReference `json:"preview,omitempty"`
}

type PreviewReference struct {
	TransactionID string          `json:"transaction_id"`
	Reclaimable   bool            `json:"reclaimable"`
	ProfileName   string          `json:"profile_name"`
	Deadline      time.Time       `json:"deadline"`
	SaveOnCommit  bool            `json:"save_on_commit,omitempty"`
	Profile       profile.Profile `json:"profile"`
}

type ProfileReference struct {
	Name string `json:"name"`
}

type ProfileMatch struct {
	Name  string `json:"name"`
	Score int    `json:"score"`
}

type ProfileSummary struct {
	Priority                int                   `json:"priority,omitempty"`
	Name                    string                `json:"name"`
	OutputCount             int                   `json:"output_count"`
	EnabledOutputs          int                   `json:"enabled_outputs"`
	ConnectedOutputs        int                   `json:"connected_outputs"`
	ConnectedEnabledOutputs int                   `json:"connected_enabled_outputs"`
	ExactDisplayMatch       bool                  `json:"exact_display_match"`
	MatchScore              int                   `json:"match_score"`
	MatchReasons            []profile.MatchReason `json:"match_reasons"`
	UpdatedAt               time.Time             `json:"updated_at"`
	Active                  bool                  `json:"active"`
	Recommended             bool                  `json:"recommended"`
}

type MonitorSummary struct {
	Key           string  `json:"key"`
	MatchKey      string  `json:"match_key"`
	Serial        string  `json:"serial"`
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	Make          string  `json:"make"`
	Model         string  `json:"model"`
	Mode          string  `json:"mode"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	RefreshRate   float64 `json:"refresh_rate"`
	X             int     `json:"x"`
	Y             int     `json:"y"`
	Scale         float64 `json:"scale"`
	Transform     int     `json:"transform"`
	LogicalWidth  int     `json:"logical_width"`
	LogicalHeight int     `json:"logical_height"`
	Internal      bool    `json:"internal"`
	Focused       bool    `json:"focused"`
	Enabled       bool    `json:"enabled"`
	Usable        bool    `json:"usable"`
	Health        string  `json:"health"`
	// MirrorOf names the connector this monitor mirrors, empty when it drives
	// its own image. A mirroring monitor shares the position of its source, so
	// anything drawing a layout has to leave it out and name it separately.
	MirrorOf string `json:"mirror_of,omitempty"`
	// Fallback is set when the daemon runs this display below its saved
	// settings because it would not stay on at them. The profile is unchanged.
	Fallback *MonitorFallback `json:"fallback,omitempty"`
}

// MonitorFallback explains a display the daemon stepped down. Reason is
// "dropping" (it kept disconnecting right after connecting) or "no_mode" (it
// kept coming back without a mode). Running says how it runs now, in words,
// such as "without VRR" or "at 120 Hz without VRR".
type MonitorFallback struct {
	Reason  string `json:"reason"`
	Running string `json:"running"`
}

// EditorDocument is the richer, on-demand view used by compact graphical
// editors. Status stays deliberately small because it is broadcast whenever
// anything changes; mode lists and a complete profile-shaped draft are only
// fetched when an editor is actually open.
type EditorDocument struct {
	MonitorSetHash                string `json:"monitor_set_hash,omitempty"`
	WorkspacePersistenceSupported bool   `json:"workspace_persistence_supported"`
	// WorkspaceStrategies lists the strategies this daemon can save, so an
	// editor offers Per display only when the daemon understands it.
	WorkspaceStrategies []profile.WorkspaceStrategy `json:"workspace_strategies"`
	// WorkspacePerDisplayDelegate names what runs per-display workspaces in
	// place of hyprmoncfg ("omarchy"), or is empty when hyprmoncfg runs them.
	// The per-display plans in this document then show the delegate's blocks.
	WorkspacePerDisplayDelegate string `json:"workspace_per_display_delegate,omitempty"`
	// VRRModes lists the VRR values edit_profile accepts, so an editor offers
	// only modes this daemon can save.
	VRRModes              []int                      `json:"vrr_modes"`
	Profile               profile.Profile            `json:"profile"`
	Profiles              []profile.Profile          `json:"profiles"`
	Displays              []EditorDisplay            `json:"displays"`
	WorkspacePlan         []WorkspacePlan            `json:"workspace_plan"`
	ProfileWorkspacePlans map[string][]WorkspacePlan `json:"profile_workspace_plans"`
	SourceProfile         string                     `json:"source_profile,omitempty"`
	SuggestedProfile      string                     `json:"suggested_profile,omitempty"`
}

type EditorDraft struct {
	Profile       profile.Profile `json:"profile"`
	WorkspacePlan []WorkspacePlan `json:"workspace_plan"`
}

// PerDisplayWorkspaces describes per-display numbering: each display owns a
// block of BlockSize workspace numbers, and has the first Slots of them.
type PerDisplayWorkspaces struct {
	BlockSize int `json:"block_size"`
	Slots     int `json:"slots"`
	// Delegate names what runs the workspaces, "omarchy", and is absent
	// when hyprmoncfg runs them itself.
	Delegate string `json:"delegate,omitempty"`
	// Blocks is each connected display's block, by connector.
	Blocks []DisplayBlock `json:"blocks"`
}

// DisplayBlock is the block a connected display owns: block 1 holds
// workspaces 11-20.
type DisplayBlock struct {
	OutputName string `json:"output_name"`
	Block      int    `json:"block"`
}

type WorkspacePlan struct {
	OutputKey  string   `json:"output_key"`
	OutputName string   `json:"output_name"`
	Workspaces []string `json:"workspaces"`
}

type EditorDisplay struct {
	Key            string    `json:"key"`
	Focused        bool      `json:"focused"`
	Internal       bool      `json:"internal"`
	DPMS           bool      `json:"dpms"`
	PhysicalWidth  int       `json:"physical_width"`
	PhysicalHeight int       `json:"physical_height"`
	Workspace      string    `json:"workspace,omitempty"`
	AvailableModes []string  `json:"available_modes"`
	ScaleOptions   []float64 `json:"scale_options"`
	// RotationAutoSupported is true for a built-in panel on a device with an
	// orientation sensor: only then may an editor offer automatic rotation.
	RotationAutoSupported bool `json:"rotation_auto_supported"`
}

// EditorRotation is what the editor needs to know about the orientation
// sensor: whether it exists, and how far it turns the live layout.
type EditorRotation struct {
	Available bool
	Quarters  int
}

// BuildEditor turns live Hyprland state into an editable profile without
// dropping settings Hyprland cannot report back accurately. Those fields are
// recovered from the exact active profile, or from the best hardware match
// when the live layout is custom. This lets a compact editor change scale or
// position without silently erasing HDR, ICC, or luminance configuration.
func BuildEditor(profiles []profile.Profile, monitors []hypr.Monitor, rules []hypr.WorkspaceRule) EditorDocument {
	return BuildEditorWith(profiles, monitors, rules, EditorRotation{})
}

// BuildEditorWith builds the editor document for live state the orientation
// sensor may have turned. The draft always describes the upright layout.
func BuildEditorWith(profiles []profile.Profile, monitors []hypr.Monitor, rules []hypr.WorkspaceRule, rotation EditorRotation) EditorDocument {
	draft, sourceName, suggestedName := profile.EditorProfileFromOrientedState(profiles, monitors, rules, rotation.Quarters)
	document := EditorDocument{
		MonitorSetHash:                HardwareSnapshotHash(monitors),
		WorkspacePersistenceSupported: true,
		WorkspaceStrategies:           profile.WorkspaceStrategies(),
		WorkspacePerDisplayDelegate:   profile.PerDisplayDelegate(),
		VRRModes:                      profile.VRRModes(),
		Profile:                       draft,
		Profiles:                      append([]profile.Profile{}, profiles...),
		Displays:                      make([]EditorDisplay, 0, len(monitors)),
		WorkspacePlan:                 BuildEditorDraft(draft).WorkspacePlan,
		ProfileWorkspacePlans:         make(map[string][]WorkspacePlan, len(profiles)),
		SourceProfile:                 sourceName,
		SuggestedProfile:              suggestedName,
	}
	for _, saved := range profiles {
		document.ProfileWorkspacePlans[saved.Name] = BuildEditorDraft(saved).WorkspacePlan
	}

	matchCounts := hypr.MonitorMatchCounts(monitors)
	for _, monitor := range monitors {
		modes := append([]string(nil), monitor.AvailableModes...)
		current := monitor.ModeString()
		found := false
		for _, mode := range modes {
			if mode == current {
				found = true
				break
			}
		}
		if current != "" && !found {
			modes = append([]string{current}, modes...)
		}
		document.Displays = append(document.Displays, EditorDisplay{
			Key:                   hypr.MonitorOutputKey(monitor, matchCounts),
			Focused:               monitor.Focused,
			Internal:              monitor.IsInternal(),
			DPMS:                  monitor.DPMSStatus,
			PhysicalWidth:         monitor.PhysicalWidth,
			PhysicalHeight:        monitor.PhysicalHeight,
			Workspace:             monitor.ActiveWorkspace.Name,
			RotationAutoSupported: rotation.Available && monitor.IsInternal(),
			AvailableModes:        modes,
			ScaleOptions:          editorScaleOptions(monitor.Width, monitor.Height, monitor.Scale),
		})
	}

	return document
}

func BuildEditorDraft(draft profile.Profile) EditorDraft {
	plan := make([]WorkspacePlan, 0, len(draft.Outputs))
	byKey := make(map[string]int, len(draft.Outputs))
	for _, output := range draft.Outputs {
		if !output.Enabled || output.MirrorOf != "" {
			continue
		}
		byKey[output.Key] = len(plan)
		plan = append(plan, WorkspacePlan{
			OutputKey:  output.Key,
			OutputName: output.Name,
			Workspaces: []string{},
		})
	}
	for _, rule := range profile.ResolveWorkspaceRules(draft, nil) {
		if index, ok := byKey[rule.OutputKey]; ok {
			plan[index].Workspaces = append(plan[index].Workspaces, rule.Workspace)
		}
	}
	return EditorDraft{Profile: draft, WorkspacePlan: plan}
}

// LiveWorkspacePlan reuses the backend's hardware identity and monitor-rule
// matching without inferring or regenerating a saved workspace strategy.
func LiveWorkspacePlan(monitors []hypr.Monitor, rules []hypr.WorkspaceRule) []WorkspacePlan {
	plan := make([]WorkspacePlan, 0, len(monitors))
	byKey := make(map[string]int, len(monitors))
	counts := hypr.MonitorMatchCounts(monitors)
	for _, monitor := range monitors {
		if monitor.Disabled || monitor.MirrorOf != "" || monitor.Name == "FALLBACK" || monitor.Width <= 0 || monitor.Height <= 0 {
			continue
		}
		key := hypr.MonitorOutputKey(monitor, counts)
		byKey[key] = len(plan)
		plan = append(plan, WorkspacePlan{OutputKey: key, OutputName: monitor.Name, Workspaces: []string{}})
	}
	for _, rule := range profile.WorkspaceSettingsFromHypr(monitors, rules).Rules {
		if index, ok := byKey[rule.OutputKey]; ok {
			plan[index].Workspaces = append(plan[index].Workspaces, rule.Workspace)
		}
	}
	return plan
}

// editorScaleOptions is the Scale list both editors show; see
// scaling.SharpChoices.
func editorScaleOptions(width, height int, current float64) []float64 {
	return scaling.SharpChoices(width, height, current)
}

func Build(version string, daemonRunning bool, profiles []profile.Profile, monitors []hypr.Monitor, rules []hypr.WorkspaceRule, opts profile.MatchOptions) Document {
	document := Document{
		MonitorSetHash: HardwareSnapshotHash(monitors),
		SchemaVersion:  SchemaVersion,
		Version:        version,
		Daemon:         Daemon{Running: daemonRunning},
		Profiles:       make([]ProfileSummary, 0, len(profiles)),
		Monitors:       make([]MonitorSummary, 0, len(monitors)),
		WorkspacePlan:  LiveWorkspacePlan(monitors, rules),
	}

	activeName := ""
	if active, ok := profile.OrientedExactStateMatch(profiles, monitors, rules, opts.OrientationQuarters); ok {
		activeName = active.Name
		document.ActiveProfile = &ProfileReference{Name: active.Name}
		if active.Workspaces.Enabled && active.Workspaces.Strategy == profile.WorkspaceStrategyPerDisplay {
			document.PerDisplayWorkspaces = perDisplayWorkspaces(active, monitors)
		}
	}

	recommendedName := ""
	if recommended, score, ok := profile.BestMatchWith(profiles, monitors, opts); ok {
		recommendedName = recommended.Name
		document.RecommendedProfile = &ProfileMatch{Name: recommended.Name, Score: score}
	}

	opts = opts.WithProfiles(profiles)
	for _, saved := range profiles {
		match := profile.EvaluateMatchWith(saved, monitors, opts)
		enabledOutputs := 0
		for _, output := range saved.Outputs {
			if output.Enabled {
				enabledOutputs++
			}
		}
		document.Profiles = append(document.Profiles, ProfileSummary{
			Name:                    saved.Name,
			Priority:                saved.Priority,
			OutputCount:             len(saved.Outputs),
			EnabledOutputs:          enabledOutputs,
			ConnectedOutputs:        match.EnabledMatched + match.DisabledMatched + match.ModelMatched,
			ConnectedEnabledOutputs: match.ConnectedEnabledOutputs,
			ExactDisplayMatch:       match.ExactDisplayMatch(),
			MatchScore:              match.Score,
			MatchReasons:            profile.ExplainMatch(match),
			UpdatedAt:               saved.UpdatedAt,
			Active:                  saved.Name == activeName,
			Recommended:             saved.Name == recommendedName,
		})
	}

	matchCounts := hypr.MonitorMatchCounts(monitors)
	for _, monitor := range monitors {
		logicalWidth, logicalHeight := monitor.LogicalSize()
		document.Monitors = append(document.Monitors, MonitorSummary{
			Key:           hypr.MonitorOutputKey(monitor, matchCounts),
			MatchKey:      monitor.HardwareKey(),
			Serial:        monitor.Serial,
			Name:          monitor.Name,
			Description:   monitor.Description,
			Make:          monitor.Make,
			Model:         monitor.Model,
			Mode:          monitor.ModeString(),
			Width:         monitor.Width,
			Height:        monitor.Height,
			RefreshRate:   monitor.RefreshRate,
			X:             monitor.X,
			Y:             monitor.Y,
			Scale:         monitor.Scale,
			Transform:     monitor.Transform,
			LogicalWidth:  logicalWidth,
			LogicalHeight: logicalHeight,
			Internal:      monitor.IsInternal(),
			Focused:       monitor.Focused,
			Enabled:       !monitor.Disabled,
			Usable:        !monitor.Disabled && monitor.DPMSStatus && monitor.Width > 0 && monitor.Height > 0 && monitor.Name != "FALLBACK",
			Health:        monitorHealth(monitor),
			MirrorOf:      monitor.MirrorOf,
		})
	}

	return document
}

func perDisplayWorkspaces(active profile.Profile, monitors []hypr.Monitor) *PerDisplayWorkspaces {
	connected := make(map[string]bool, len(monitors))
	for _, monitor := range monitors {
		if !monitor.Disabled && monitor.MirrorOf == "" {
			connected[monitor.Name] = true
		}
	}
	result := &PerDisplayWorkspaces{
		BlockSize: profile.PerDisplayBlockSize,
		Slots:     active.Workspaces.PerDisplaySlots(),
		Delegate:  profile.PerDisplayDelegate(),
		Blocks:    []DisplayBlock{},
	}
	for key, block := range profile.PerDisplayBlocks(active, monitors) {
		if output, ok := active.OutputByKey(key); ok && connected[output.Name] && block >= 0 {
			result.Blocks = append(result.Blocks, DisplayBlock{OutputName: output.Name, Block: block})
		}
	}
	sort.Slice(result.Blocks, func(i, j int) bool { return result.Blocks[i].Block < result.Blocks[j].Block })
	return result
}
