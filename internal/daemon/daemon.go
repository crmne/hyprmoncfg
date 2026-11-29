package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crmne/hyprmoncfg/internal/apply"
	"github.com/crmne/hyprmoncfg/internal/config"
	"github.com/crmne/hyprmoncfg/internal/hypr"
	"github.com/crmne/hyprmoncfg/internal/ipc"
	"github.com/crmne/hyprmoncfg/internal/lid"
	"github.com/crmne/hyprmoncfg/internal/omarchywatch"
	"github.com/crmne/hyprmoncfg/internal/orientation"
	"github.com/crmne/hyprmoncfg/internal/profile"
	"github.com/crmne/hyprmoncfg/internal/profileio"
	"github.com/crmne/hyprmoncfg/internal/suspend"
)

const defaultHotplugDebounce = 300 * time.Millisecond

type Config struct {
	PowerAwareRefresh bool
	ReadBatteryState  func() (battery bool, known bool)
	Debounce          time.Duration
	// HotplugDebounce is the wait after a real monitor event, shorter than
	// Debounce so a plugged-in display lands in place quickly.
	HotplugDebounce     time.Duration
	WakeSettle          time.Duration
	PollInterval        time.Duration
	LidPollInterval     time.Duration
	EventRetry          time.Duration
	RecoveryInterval    time.Duration
	RecoveryMaxInterval time.Duration
	QueryTimeout        time.Duration
	ForcedProfile       string
	MonitorsConf        string
	HyprConfig          string
	// ConfigDir is where the managed/unmanaged choice is recorded, so it
	// outlives a daemon restart. Empty means always managed.
	ConfigDir string
	// ClaimWatcher and ReleaseWatcher move Omarchy's monitor watcher out of the
	// way and hand it back. The command wires these integrations only on Omarchy.
	ClaimWatcher   func(context.Context)
	ReleaseWatcher func(context.Context) error
	LaptopToggle   *omarchywatch.LaptopToggle
	// PanelSettings reports edits made in Omarchy's display panel. Nil means
	// there is no such panel to follow.
	PanelSettings *omarchywatch.PanelSettings
	WakeConfig    *omarchywatch.WakeConfig
	// ConnectorStates reads which DRM connectors are connected and which
	// the kernel still routes a CRTC to. Nil turns stale-CRTC recovery off.
	ConnectorStates func() []hypr.DRMConnectorState
	// SwitchConsole switches to another console and back, staying away for
	// the given time. Nil leaves stale-CRTC recovery to the user.
	SwitchConsole func(context.Context, time.Duration) error
	// WatchOrientation reports the device orientation from its sensor, and
	// ReadTabletMode whether a convertible is folded into tablet mode. Nil
	// WatchOrientation turns automatic rotation off.
	WatchOrientation func(context.Context) <-chan orientation.Reading
	ReadTabletMode   func() (bool, error)
	Logf             func(format string, args ...any)
}

type Service struct {
	client        *hypr.Client
	store         *profile.Store
	engine        apply.Engine
	cfg           Config
	writeMu       sync.Mutex
	pendingMu     sync.Mutex
	pending       *pendingTransaction
	manualMu      sync.Mutex
	manualSet     string
	manualProfile profile.Profile
	notifyMu      sync.RWMutex
	notify        func()
	applied       *appliedState
	rejected      *rejectedAutomaticApply
	fallbacks     *displayFallbacks
	staleCRTC     *staleCRTCRecovery
	rotation      *autoRotation
	workspaces    *workspaceMemory
	// luaDialect remembers whether the running Hyprland reads a Lua config,
	// for when it is too busy to say. Waking displays right after resume is
	// exactly when it tends to be.
	luaDialect atomic.Bool
	// wakeRequested is set right after resume or opening the lid, while
	// displays that still report DPMS off count as a failed wake.
	wakeRequested  atomic.Bool
	lastSeenHash   string
	lastProfile    profile.Profile
	lastMonitorSet string
	lastLidState   lid.State
	// The lid fields are written by the event loop and read by IPC handlers
	// that apply or score profiles while the loop runs, so they are atomic
	// rather than guarded by writeMu, which the loop must not wait on.
	lidState     atomicLidState
	lidSupported atomic.Bool

	readLid      func(context.Context) (lid.State, error)
	watchLid     func(context.Context, time.Duration) (<-chan lid.State, <-chan error)
	watchSuspend func(context.Context) <-chan bool
}

var errDisplaysSleeping = errors.New("displays are sleeping")
var errIncompleteWake = errors.New("an enabled display is still asleep after a wake request")

// wakeRetryLimit bounds how often the daemon repeats a wake it was asked for.
// Right after resume or opening the lid, displays still reporting DPMS off
// are a wake that did not take, not a choice to sleep.
const wakeRetryLimit = 3

var errPreviewActive = errors.New("interactive preview is active")

type displaySleepTransition uint8

const (
	displaySleepUnchanged displaySleepTransition = iota
	displaySleepEntered
	displaySleepExited
)

type displaySleepGuard struct {
	sleeping bool
}

func (g *displaySleepGuard) Observe(monitors []hypr.Monitor) displaySleepTransition {
	switch displayPowerState(monitors) {
	case displayPowerAsleep:
		if !g.sleeping {
			g.sleeping = true
			return displaySleepEntered
		}
	case displayPowerAwake:
		if g.sleeping {
			g.sleeping = false
			return displaySleepExited
		}
	}
	return displaySleepUnchanged
}

func (g *displaySleepGuard) MarkSleeping() bool {
	if g.sleeping {
		return false
	}
	g.sleeping = true
	return true
}

type displayPower uint8

const (
	displayPowerUnknown displayPower = iota
	displayPowerAwake
	displayPowerAsleep
)

func displayPowerState(monitors []hypr.Monitor) displayPower {
	enabled := 0
	for _, monitor := range monitors {
		if monitor.Disabled {
			continue
		}
		enabled++
		if monitor.DPMSStatus {
			return displayPowerAwake
		}
	}
	if enabled > 0 {
		return displayPowerAsleep
	}
	return displayPowerUnknown
}

func New(client *hypr.Client, store *profile.Store, cfg Config) *Service {
	if cfg.Debounce <= 0 {
		cfg.Debounce = 1200 * time.Millisecond
	}
	if cfg.HotplugDebounce <= 0 {
		cfg.HotplugDebounce = defaultHotplugDebounce
	}
	cfg.HotplugDebounce = min(cfg.HotplugDebounce, cfg.Debounce)
	if cfg.WakeSettle <= 0 {
		cfg.WakeSettle = 2 * time.Second
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 5 * time.Second
	}
	if cfg.LidPollInterval <= 0 {
		cfg.LidPollInterval = lid.DefaultPollInterval
	}
	if cfg.EventRetry <= 0 {
		cfg.EventRetry = 5 * time.Second
	}
	if cfg.RecoveryInterval <= 0 {
		cfg.RecoveryInterval = 2 * time.Second
	}
	if cfg.RecoveryMaxInterval < cfg.RecoveryInterval {
		cfg.RecoveryMaxInterval = max(30*time.Second, cfg.RecoveryInterval)
	}
	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = 750 * time.Millisecond
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	return &Service{
		client: client,
		store:  store,
		engine: apply.Engine{
			Client:             client,
			QueryTimeout:       cfg.QueryTimeout,
			LaptopToggle:       cfg.LaptopToggle,
			WakeConfig:         cfg.WakeConfig,
			MonitorsConfPath:   cfg.MonitorsConf,
			HyprlandConfigPath: cfg.HyprConfig,
			Logf:               cfg.Logf,
		},
		cfg:          cfg,
		fallbacks:    newDisplayFallbacks(cfg.ConfigDir, cfg.Logf),
		workspaces:   newWorkspaceMemory(),
		rotation:     newAutoRotation(cfg.ConfigDir, cfg.Logf),
		staleCRTC:    &staleCRTCRecovery{now: time.Now, away: staleCRTCConsoleAway, returnWait: staleCRTCConsoleReturn},
		readLid:      lid.ReadState,
		watchLid:     lid.Watch,
		watchSuspend: suspend.Watch,
	}
}

// Run watches display and session events and reconciles layouts until ctx is canceled.
func (s *Service) Run(ctx context.Context) error {
	if s.client == nil || s.store == nil {
		return fmt.Errorf("daemon not initialized")
	}
	if err := s.store.Ensure(); err != nil {
		return err
	}
	s.ensureConfigInclude(ctx)

	var probeGeneration uint64
	type trigger struct {
		generation uint64
		reason     string
		delay      time.Duration
	}
	triggerCh := make(chan trigger, 8)
	pushTrigger := func(reason string, delay time.Duration) {
		select {
		case triggerCh <- trigger{generation: probeGeneration, reason: reason, delay: delay}:
		default:
		}
	}

	pushTrigger("startup", s.cfg.Debounce)

	var lidStates <-chan lid.State
	var lidErrs <-chan error
	if state, err := s.readLid(ctx); err != nil {
		s.cfg.Logf("lid events disabled: %v", err)
	} else {
		s.lidSupported.Store(true)
		s.setLidState(state)
		s.cfg.Logf("lid state: %s", state)
		lidStates, lidErrs = s.watchLid(ctx, s.cfg.LidPollInterval)
	}

	suspendEvents := s.watchSuspend(ctx)

	events, eventErrs := s.client.SubscribeMonitorEvents(ctx)
	var eventRetry <-chan time.Time
	scheduleEventRetry := func() {
		if eventRetry == nil {
			eventRetry = time.After(s.cfg.EventRetry)
		}
	}

	// Query the compositor on one bounded worker. Dock enumeration can stop
	// hyprctl responding; it must not stop raw events, suspend or cancellation
	// from being consumed. A single pending slot coalesces the hotplug burst.
	type monitorProbe struct {
		generation uint64
		reason     string
		monitors   []hypr.Monitor
		err        error
	}
	type probeRequest struct {
		reason     string
		generation uint64
	}
	systemSuspended := false
	probeRequests := make(chan probeRequest, 1)
	probeResults := make(chan monitorProbe, 1)
	requestProbe := func(reason string) {
		request := probeRequest{reason, probeGeneration}
		select {
		case probeRequests <- request:
			return
		default:
		}
		// Keep the newest queued topology generation while one read is in flight.
		select {
		case <-probeRequests:
		default:
		}
		select {
		case probeRequests <- request:
		default:
		}
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	defer func() { stopWorker(); <-workerDone }()

	go func() {
		defer close(workerDone)
		for {
			select {
			case <-workerCtx.Done():
				return
			case request := <-probeRequests:
				monitors, err := s.queryMonitors(workerCtx)
				select {
				case probeResults <- monitorProbe{request.generation, request.reason, monitors, err}:
				case <-workerCtx.Done():
					return
				}
			}
		}
	}()

	// A workspace switch rereads the monitors so each display's workspace
	// is known when it disconnects.
	workspaceProbe := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-workspaceProbe:
				_, _ = s.queryMonitors(workerCtx)
			}
		}
	}()

	// The orientation sensor turns built-in panels that rotate
	// automatically. Readings settle briefly, as the device is still moving.
	var orientationReadings <-chan orientation.Reading
	var tabletModeTicks <-chan time.Time
	if s.cfg.WatchOrientation != nil {
		orientationReadings = s.cfg.WatchOrientation(ctx)
		if s.cfg.ReadTabletMode != nil {
			s.rotation.observeTabletMode(s.cfg.ReadTabletMode())
			tabletModeTicker := time.NewTicker(rotationTabletModePoll)
			defer tabletModeTicker.Stop()
			tabletModeTicks = tabletModeTicker.C
		}
	}

	pollTicker := time.NewTicker(s.cfg.PollInterval)
	defer pollTicker.Stop()
	recoveryTimer := time.NewTimer(time.Hour)
	recoveryTimer.Stop()
	defer recoveryTimer.Stop()
	var recoveryCh <-chan time.Time
	var lastBattery, lastPowerKnown bool
	recoveryDelay := s.cfg.RecoveryInterval
	stopRecovery := func() {
		recoveryTimer.Stop()
		recoveryCh = nil
		recoveryDelay = s.cfg.RecoveryInterval
	}
	scheduleRecovery := func() {
		if recoveryCh != nil {
			return
		}
		s.cfg.Logf("display apply will retry in %s", recoveryDelay)
		recoveryTimer.Reset(recoveryDelay)
		recoveryCh = recoveryTimer.C
		recoveryDelay = min(s.cfg.RecoveryMaxInterval, recoveryDelay*2)
	}

	// A gently woken display gets its saved settings once it has stayed
	// connected long enough; this wakes the loop for that apply.
	settleTimer := time.NewTimer(time.Hour)
	settleTimer.Stop()
	defer settleTimer.Stop()
	var settleCh <-chan time.Time
	armSettle := func() {
		settleTimer.Stop()
		settleCh = nil
		if wait, ok := s.fallbacks.settleDelay(); ok {
			settleTimer.Reset(wait + 50*time.Millisecond)
			settleCh = settleTimer.C
		}
	}

	debounceTimer := time.NewTimer(s.cfg.Debounce)
	if !debounceTimer.Stop() {
		<-debounceTimer.C
	}

	pending := false
	wakeRetries := 0
	flaps := newLinkFlaps()
	requestWake := func() {
		s.wakeDisplays(ctx)
		wakeRetries = wakeRetryLimit
		s.wakeRequested.Store(true)
	}
	endWakeRequest := func() {
		wakeRetries = 0
		s.wakeRequested.Store(false)
	}
	var pendingGeneration uint64
	topologyProbePending := false
	settlingAfterWake := false
	displayGuard := displaySleepGuard{}
	stopDebounce := func() {
		if !debounceTimer.Stop() {
			select {
			case <-debounceTimer.C:
			default:
			}
		}
	}
	deferForDisplaySleep := func(reason string) {
		stopRecovery()
		s.cfg.LaptopToggle.Reset()
		pending = true
		settlingAfterWake = false
		stopDebounce()
		if reason != "" {
			s.cfg.Logf("automatic switching deferred while displays sleep: %s", reason)
		}
	}
	scheduleMonitorTrigger := func(reason string) {
		delay := monitorTriggerDelay(reason, s.cfg)
		if settlingAfterWake {
			delay = s.cfg.WakeSettle
		}
		// A display due for a gentler setting has just disconnected. Write
		// its new rule before it comes back, so it reconnects in one modeset.
		if strings.HasPrefix(reason, fallbackTriggerPrefix) {
			delay = 0
		}
		pushTrigger(reason, delay)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-settleCh:
			settleCh = nil
			s.fallbacks.settleFired()
			if systemSuspended {
				continue
			}
			pushTrigger("display-settled", 0)
		case <-recoveryCh:
			recoveryCh = nil
			if !config.IsManaged(s.cfg.ConfigDir) || displayGuard.sleeping || systemSuspended {
				stopRecovery()
				continue
			}
			s.pendingMu.Lock()
			previewing := s.pending != nil
			s.pendingMu.Unlock()
			if previewing {
				scheduleRecovery()
				continue
			}
			pushTrigger("display-recovery", s.cfg.Debounce)
		case err, ok := <-eventErrs:
			if !ok {
				eventErrs = nil
				if events == nil {
					scheduleEventRetry()
				}
				continue
			}
			if err != nil {
				s.cfg.Logf("socket2 unavailable: %v; retrying in %s", err, s.cfg.EventRetry)
			}
		case reading, ok := <-orientationReadings:
			if !ok {
				orientationReadings = nil
				continue
			}
			statusChanged, turnChanged := s.rotation.observe(reading)
			if turnChanged {
				pushTrigger("rotation", rotationSettle)
			}
			if statusChanged {
				s.signalChange()
			}
		case <-tabletModeTicks:
			if s.rotation.observeTabletMode(s.cfg.ReadTabletMode()) {
				pushTrigger("rotation", rotationSettle)
				s.signalChange()
			}
		case ev, ok := <-events:
			if !ok {
				events = nil
				if eventErrs == nil {
					scheduleEventRetry()
				}
				continue
			}
			if systemSuspended {
				continue
			}
			if ev.Type == hypr.EventWorkspace {
				select {
				case workspaceProbe <- struct{}{}:
				default:
				}
				continue
			}
			reason := string(ev.Type) + ":" + ev.Value
			name := ev.Value
			if parts := strings.SplitN(name, ",", 3); len(parts) > 1 {
				name = parts[1]
			}
			if !(hypr.Monitor{Name: name}).IsInternal() {
				s.cfg.LaptopToggle.Reset()
			}
			s.cfg.Logf("monitor event received: %s connector=%s", ev.Type, name)
			if ev.Type == hypr.EventMonitorRemoved {
				flaps.Removed(name, time.Now())
			}
			if s.fallbacks.observeEvent(ev, time.Now(), displayGuard.sleeping) {
				reason = fallbackTriggerPrefix + reason
			}
			armSettle()
			probeGeneration++
			// A consumed hotplug invalidates any earlier debounce or busy retry.
			// Other trigger sources must also wait for this generation's probe.
			pending = false
			stopDebounce()
			topologyProbePending = true
			if !systemSuspended {
				requestProbe(reason)
			}
		case <-eventRetry:
			eventRetry = nil
			if events == nil && eventErrs == nil {
				events, eventErrs = s.client.SubscribeMonitorEvents(ctx)
			}
		case sleeping, ok := <-suspendEvents:
			if !ok {
				suspendEvents = nil
				continue
			}
			probeGeneration++
			systemSuspended = sleeping
			topologyProbePending = false
			if sleeping {
				s.fallbacks.pauseRestoration()
				stopRecovery()
				s.cfg.LaptopToggle.Reset()
				// A lid close that suspends the machine must not be applied on
				// resume: by then the lid is usually open again, and honoring
				// the stale close would turn the panel off in the user's face.
				if pending {
					s.cfg.Logf("suspending; dropped the pending trigger")
				}
				pending = false
				settlingAfterWake = false
				endWakeRequest()
				flaps.Reset()
				stopDebounce()
				continue
			}
			s.cfg.Logf("resumed from sleep; waking displays")
			flaps.Reset()
			s.cfg.LaptopToggle.Reset()
			s.refreshLidState(ctx)
			requestWake()
			displayGuard.sleeping = false
			settlingAfterWake = true
			pushTrigger("resume", s.cfg.WakeSettle)
		case state, ok := <-lidStates:
			if !ok {
				lidStates = nil
				continue
			}
			if systemSuspended {
				continue
			}
			if state != s.lidState.Load() {
				s.cfg.LaptopToggle.Reset()
				s.setLidState(state)
				s.clearManualOverride()
				reason := "lid:" + string(state)
				if state == lid.Open {
					// Waking changes DPMS state. Older probes must not put the
					// sleep guard back to sleep and cancel this reconciliation.
					probeGeneration++
					pending = false
					stopDebounce()
					// Opening the lid is an explicit ask for light. Wake the
					// displays instead of waiting for a keypress to do it.
					requestWake()
					flaps.Reset()
					if displayGuard.sleeping {
						displayGuard.sleeping = false
						settlingAfterWake = true
					}
					if topologyProbePending {
						// The invalidated hotplug still needs a fresh probe;
						// keep that obligation before starting its debounce.
						requestProbe(reason)
						continue
					}
				}
				if state == lid.Closed {
					endWakeRequest()
				}
				if displayGuard.sleeping {
					deferForDisplaySleep(reason)
				} else {
					scheduleMonitorTrigger(reason)
				}
			}
		case err, ok := <-lidErrs:
			if !ok {
				lidErrs = nil
				continue
			}
			if err != nil {
				s.cfg.Logf("lid state unavailable: %v", err)
			}
		case <-pollTicker.C:
			if systemSuspended {
				continue
			}
			if s.cfg.PowerAwareRefresh {
				battery, known := s.batteryState()
				if known && (!lastPowerKnown || battery != lastBattery) {
					scheduleMonitorTrigger("power-source")
				}
				lastBattery, lastPowerKnown = battery, known
			}
			if !systemSuspended {
				requestProbe("poll")
			}
		case probe := <-probeResults:
			if systemSuspended || probe.generation != probeGeneration {
				continue
			}
			// A poll can replace a queued event probe, but it still owes the
			// latest hotplug a result and a fresh debounce/retry afterwards.
			topologyChanged := topologyProbePending
			if topologyChanged {
				pending = false
				stopDebounce()
			}
			topologyProbePending = false
			monitors, err := probe.monitors, probe.err
			if err != nil {
				s.cfg.Logf("monitor probe failed: %v", err)
				if topologyChanged || probe.reason != "poll" {
					scheduleMonitorTrigger("monitor-query-retry")
				}
				continue
			}
			switch displayGuard.Observe(monitors) {
			case displaySleepEntered:
				if wakeRetries > 0 {
					// The wake we were asked for has not taken yet. The pending
					// reconciliation repeats it rather than calling this sleep.
					displayGuard.sleeping = false
					continue
				}
				s.cfg.Logf("display sleep detected; pausing automatic switching")
				s.fallbacks.pauseRestoration()
				deferForDisplaySleep("")
				continue
			case displaySleepExited:
				if !s.wakeRequested.Load() {
					if relit, ok := flaps.RelitDuringSleep(monitors, time.Now()); ok {
						// The output dropped its link in standby and Hyprland
						// lit it again on re-adding it. Nobody asked for light:
						// put it back to sleep and keep the reconciliation
						// deferred until a real wake, which applies the profile.
						flaps.Consume(relit)
						displayGuard.sleeping = true
						s.cfg.Logf("display link flap during sleep; keeping displays asleep: %s", strings.Join(relit, ", "))
						s.sleepDisplays(ctx, relit)
						deferForDisplaySleep("")
						continue
					}
				}
				flaps.Reset()
				s.cfg.LaptopToggle.Reset()
				settlingAfterWake = true
				s.cfg.Logf("display wake detected; waiting %s for monitors to settle", s.cfg.WakeSettle)
				scheduleMonitorTrigger("display-wake")
				continue
			}
			if displayGuard.sleeping {
				continue
			}

			if topologyChanged || probe.reason != "poll" {
				if len(monitors) == 0 {
					scheduleMonitorTrigger(fallbackTriggerPrefix + "disconnected")
				} else {
					scheduleMonitorTrigger(probe.reason)
				}
				continue
			}

			h := profile.MonitorStateHash(monitors)
			_, toggleChanged, toggleErr := s.cfg.LaptopToggle.Changed()
			if toggleErr != nil {
				s.cfg.Logf("read Omarchy laptop toggle: %v", toggleErr)
			}
			if !s.writeMu.TryLock() {
				// An interactive writer owns state; a later event/poll reconciles it.
				continue
			}
			stateChanged := h != s.lastSeenHash
			s.lastSeenHash = h
			s.writeMu.Unlock()
			if stateChanged || toggleChanged {
				scheduleMonitorTrigger("poll-change")
			}
		case next := <-triggerCh:
			if systemSuspended || next.generation != probeGeneration {
				continue
			}
			if topologyProbePending {
				s.cfg.Logf("deferred trigger while monitor probe pending: %s", next.reason)
				continue
			}
			if displayGuard.sleeping {
				deferForDisplaySleep(next.reason)
				continue
			}
			s.cfg.Logf("triggered: %s", next.reason)
			pending = true
			pendingGeneration = next.generation
			stopDebounce()
			debounceTimer.Reset(next.delay)
		case <-debounceTimer.C:
			if systemSuspended || !pending || pendingGeneration != probeGeneration || topologyProbePending {
				continue
			}
			err := s.tryApplyBest(ctx)
			if errors.Is(err, errWriterBusy) || errors.Is(err, ipc.ErrCompositorBusy) {
				// A settled topology may not emit another event after a transient
				// query timeout. Keep this reconciliation pending until it recovers.
				debounceTimer.Reset(s.cfg.Debounce)
				continue
			}
			if errors.Is(err, errPreviewActive) {
				pending = false
				scheduleRecovery()
				continue
			}
			if errors.Is(err, errDisplaysSleeping) || errors.Is(err, errIncompleteWake) {
				if wakeRetries > 0 {
					wakeRetries--
					s.cfg.Logf("displays still asleep after a wake request; waking them again")
					s.wakeDisplays(ctx)
					debounceTimer.Reset(s.cfg.WakeSettle)
					continue
				}
				endWakeRequest()
				if errors.Is(err, errDisplaysSleeping) {
					if displayGuard.MarkSleeping() {
						s.cfg.Logf("display sleep detected; pausing automatic switching")
					}
					deferForDisplaySleep("")
					continue
				}
				s.cfg.Logf("wake retries exhausted; leaving the awake displays usable")
				err = nil
			}

			pending = false
			settlingAfterWake = false
			endWakeRequest()
			armSettle()
			if errors.Is(err, errAutomaticApplyRejected) {
				s.cfg.Logf("automatic retry paused: %v", err)
				stopRecovery()
			} else if err != nil {
				s.cfg.Logf("apply failed: %v", err)
				scheduleRecovery()
			} else {
				stopRecovery()
			}
			s.signalChange()
		}
	}
}

// ensureConfigInclude makes the generated monitor config the last thing the
// root Hyprland config loads, before any profile is applied. Applying does this
// too, so this only covers the window before the first one.
// resolveHyprConfig locates the root config and the generated file, asking
// Hyprland which config dialect it is running.
func (s *Service) resolveHyprConfig(ctx context.Context) (config.ResolvedHyprConfig, error) {
	version := ""
	versionCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	if info, err := s.client.Version(versionCtx); err == nil {
		version = info.Version
	}
	cancel()
	return config.ResolveHyprlandConfig(version, s.cfg.MonitorsConf, s.cfg.HyprConfig)
}

func (s *Service) ensureConfigInclude(ctx context.Context) {
	version := ""
	versionCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	if info, err := s.client.Version(versionCtx); err == nil {
		version = info.Version
	}
	cancel()

	resolved, err := config.ResolveHyprlandConfig(version, s.cfg.MonitorsConf, s.cfg.HyprConfig)
	// Lua is conclusive without a version: it only comes from a .lua root
	// named explicitly. Legacy without a version is only the fallback guess.
	if err == nil && (version != "" || resolved.Format == config.HyprConfigLua) {
		s.luaDialect.Store(resolved.Format == config.HyprConfigLua)
	}
	if err != nil {
		s.cfg.Logf("could not resolve the Hyprland config: %v", err)
		return
	}

	// Keep dialect discovery above read-only: wake must retain the right syntax
	// even when monitor configuration has been handed back to Hyprland.
	if !config.IsManaged(s.cfg.ConfigDir) {
		return
	}

	// Before the first apply the generated file does not exist yet, and an
	// include naming a missing file is a config error on the next reload. The
	// apply that creates it adds the include in the same breath.
	if _, err := os.Stat(resolved.MonitorsPath); err != nil {
		return
	}

	result, err := config.EnsureIncluded(resolved.RootPath, resolved.Format, resolved.MonitorsPath)
	if err != nil {
		s.cfg.Logf("could not load %s from %s: %v", resolved.MonitorsPath, resolved.RootPath, err)
		return
	}
	if result.Changed() {
		action := "moved to the end of"
		if result.Added {
			action = "added to"
		}
		s.cfg.Logf("%s %s: %s", action, result.RootPath, result.Line)
	}
}

// refreshLidState re-reads the lid switch so decisions made now use the lid as
// it is, not as it was when the triggering event fired. The two diverge across
// a suspend: the close that suspended the machine is still the cached state
// when the resume releases the deferred apply, and honoring it would disable
// the internal panel right as the user opens the laptop.
func (s *Service) refreshLidState(ctx context.Context) {
	if !s.lidSupported.Load() {
		return
	}
	state, err := s.readLid(ctx)
	if err != nil || !state.Known() || state == s.lidState.Load() {
		return
	}
	s.cfg.Logf("lid state: %s", state)
	s.setLidState(state)
	s.clearManualOverride()
}

// wakeDisplays turns every output's DPMS on. Opening the lid or resuming from
// sleep is the user asking for light; without this the screens stay dark until
// a keypress, and an external monitor left undriven can take half a minute to
// come back on its own.
func (s *Service) wakeDisplays(ctx context.Context) {
	wakeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := s.dispatchDPMS(wakeCtx, "wake", func(lua bool) error {
		return s.client.WakeDisplays(wakeCtx, lua)
	})
	if err != nil {
		s.cfg.Logf("could not wake displays: %v", err)
	}
}

// sleepDisplays turns DPMS back off for outputs that came back lit only
// because their link dropped while the displays slept. Only those outputs are
// named, so a display the user woke in the meantime is left alone.
func (s *Service) sleepDisplays(ctx context.Context, names []string) {
	sleepCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, name := range names {
		err := s.dispatchDPMS(sleepCtx, "sleep", func(lua bool) error {
			return s.client.SleepDisplay(sleepCtx, name, lua)
		})
		if err != nil {
			s.cfg.Logf("could not put %s back to sleep: %v", name, err)
		}
	}
}

// dispatchDPMS sends a DPMS dispatch in the syntax Hyprland accepts.
func (s *Service) dispatchDPMS(ctx context.Context, what string, dispatch func(lua bool) error) error {
	// Ask briefly and keep the rest of the budget for the dispatch itself.
	// Without an answer, use the dialect seen last: guessing legacy sends
	// Lua-mode Hyprland a command it rejects, and the displays stay dark.
	luaDispatch := s.luaDialect.Load()
	versionCtx, cancelVersion := context.WithTimeout(ctx, s.cfg.QueryTimeout)
	info, err := s.client.Version(versionCtx)
	cancelVersion()
	if err == nil && info.Version != "" {
		if resolved, err := config.ResolveHyprlandConfig(info.Version, s.cfg.MonitorsConf, s.cfg.HyprConfig); err == nil {
			luaDispatch = resolved.Format == config.HyprConfigLua
			s.luaDialect.Store(luaDispatch)
		}
	}
	err = dispatch(luaDispatch)
	// With no dialect seen yet (Hyprland was too busy at startup and again
	// now), the guess is legacy. Lua-mode Hyprland says so when it rejects
	// that; resend the Lua form and remember it for the next dispatch.
	if !luaDispatch && hypr.LuaDispatchRejected(err) {
		s.cfg.Logf("Hyprland rejected the legacy %s command; retrying with Lua syntax", what)
		s.luaDialect.Store(true)
		err = dispatch(true)
	}
	return err
}

var errWriterBusy = errors.New("display writer is busy")

// atomicLidState holds the last known lid switch state. Its zero value
// reports lid.Unknown.
type atomicLidState struct{ v atomic.Value }

func (a *atomicLidState) Load() lid.State {
	if state, ok := a.v.Load().(lid.State); ok {
		return state
	}
	return lid.Unknown
}

func (a *atomicLidState) Store(state lid.State) { a.v.Store(state) }

func (s *Service) setLidState(state lid.State) {
	s.lidState.Store(state)
}

func (s *Service) matchOptions() profile.MatchOptions {
	return profile.MatchOptions{LidClosed: s.lidState.Load() == lid.Closed, OrientationQuarters: s.rotation.turn()}
}

// restoresPanelAfterWake lets an apply through the sleep guard in one case:
// the displays were just asked to wake, the lid is not closed, and a built-in
// panel is off. That is a laptop whose external display stayed asleep after
// the clamshell panel was switched off; the saved profile is what turns the
// panel back on, and waiting for the external to wake could leave no light.
func (s *Service) restoresPanelAfterWake(monitors []hypr.Monitor) bool {
	if !s.wakeRequested.Load() || s.lidState.Load() == lid.Closed {
		return false
	}
	for _, monitor := range monitors {
		if monitor.IsInternal() && monitor.Disabled {
			return true
		}
	}
	return false
}

// tryApplyBest reconciles without waiting for another writer, preserving retry states.
func (s *Service) tryApplyBest(ctx context.Context) error {
	if !s.writeMu.TryLock() {
		return errWriterBusy
	}
	defer s.writeMu.Unlock()
	return s.applyBestLocked(ctx)
}

// applyBest reconciles after a client operation without exposing preview or
// incomplete-wake control states as failures of that operation.
func (s *Service) applyBest(ctx context.Context) error {
	err := s.applyAutomatic(ctx)
	if errors.Is(err, errPreviewActive) || errors.Is(err, errIncompleteWake) {
		return nil
	}
	return err
}

// applyAutomatic serializes reconciliation and returns control states to its caller.
func (s *Service) applyAutomatic(ctx context.Context) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.applyBestLocked(ctx)
}

// applyBestLocked selects and applies the effective layout while writeMu is held.
// An incomplete explicit wake remains pending for the event loop to retry.
func (s *Service) applyBestLocked(ctx context.Context) (resultErr error) {
	started := time.Now()
	defer func() {
		s.cfg.Logf("automatic reconciliation completed elapsed=%s error=%v", time.Since(started).Round(time.Millisecond), resultErr)
	}()

	s.pendingMu.Lock()
	interactive := s.pending != nil
	s.pendingMu.Unlock()
	if interactive {
		s.cfg.Logf("automatic switching paused during interactive preview")
		return errPreviewActive
	}
	// Monitor configuration was handed back to Hyprland. Applying anything here
	// would also put the include back, undoing the hand-back on the next event.
	if !config.IsManaged(s.cfg.ConfigDir) {
		return nil
	}

	s.refreshLidState(ctx)
	// One reading for the whole pass: the event loop may record a lid change
	// meanwhile, and lastLidState must name the state this pass acted on so
	// that change is reconciled next rather than taken as already handled.
	lidState := s.lidState.Load()

	monitors, err := s.queryMonitors(ctx)
	if err != nil {
		return err
	}
	if len(monitors) == 0 {
		// Prepare known wake-sensitive displays before the next connection.
		// Leaving the last high-refresh rule here makes the first modeset
		// happen before hotplug recovery can lower it.
		if s.lastProfile.Name == "" {
			return nil
		}
		effective := s.fallbacks.apply(s.lastProfile, nil)
		if reflect.DeepEqual(effective.Outputs, s.lastProfile.Outputs) {
			return nil
		}
		engine := s.engine
		engine.PrepareDisconnected = true
		_, err := engine.Apply(ctx, effective, nil)
		// This only prepares rules. Do not run post-apply commands or record
		// a disconnected profile as successfully restored.
		return applyQueryError(err)
	}
	if displayPowerState(monitors) == displayPowerAsleep && !s.restoresPanelAfterWake(monitors) {
		return errDisplaysSleeping
	}

	hash := profile.MonitorStateHash(monitors)
	monitorSet := profile.MonitorSetHash(monitors)
	var rules []hypr.WorkspaceRule
	rulesReady := false

	var target profile.Profile
	var profiles []profile.Profile
	manualHold := false
	if s.cfg.ForcedProfile != "" {
		target, err = s.store.Load(s.cfg.ForcedProfile)
		if err != nil {
			return fmt.Errorf("forced profile %q not found: %w", s.cfg.ForcedProfile, err)
		}
	} else if manual, ok := s.manualOverride(monitorSet); ok {
		// A profile chosen by hand outranks matching until the hardware
		// changes. Standing down here instead would hand the displays to
		// whatever moved them, so re-assert the choice rather than abandon it.
		target = manual
		manualHold = true
	} else {
		profiles, err = s.store.List()
		if err != nil {
			return err
		}
		best, score, ok := profile.BestMatchWith(profiles, monitors, s.matchOptions())
		// Keep a recognized setup stable until its hardware or lid changes.
		// A transient wake layout must not select a different saved profile.
		if s.lastMonitorSet == monitorSet && s.lastLidState == lidState {
			for _, saved := range profiles {
				if saved.Name == s.lastProfile.Name && profile.EvaluateMatch(saved, monitors).ExactDisplayMatch() {
					best, score, ok = saved, profile.EvaluateMatchWith(saved, monitors, s.matchOptions()).Score, true
					break
				}
			}
		} else if ok && s.applied == nil {
			rules, err = s.queryWorkspaceRules(ctx)
			if err != nil {
				return err
			}
			rulesReady = true
			// On startup, prefer a complete saved layout already on screen
			// to a guess based only on hardware scores.
			if active, matched := profile.OrientedExactStateMatch(profiles, monitors, rules, s.rotation.turn()); matched &&
				profile.EvaluateMatch(active, monitors).ExactDisplayMatch() {
				best, score, ok = active, profile.EvaluateMatchWith(active, monitors, s.matchOptions()).Score, true
			}
		}
		if !ok {
			fallback, fallbackOK := allDisabledFallbackProfile(monitors)
			if fallbackOK {
				s.cfg.Logf("no matching profile for monitor set %s; enabling internal output", hash)
				target = fallback
			} else {
				s.cfg.Logf("no matching profile for monitor set %s", hash)
				rules, err = s.queryWorkspaceRules(ctx)
				if err != nil {
					return err
				}
				rulesReady = true
				target = liveDraft(monitors, rules)
			}
		} else {
			if lidState.Known() {
				s.cfg.Logf("best profile %q score=%d lid=%s", best.Name, score, lidState)
			} else {
				s.cfg.Logf("best profile %q score=%d", best.Name, score)
			}
			target = best
		}
	}

	if !rulesReady {
		rules, err = s.queryWorkspaceRules(ctx)
		if err != nil {
			return err
		}
	}

	target = s.importPanelEdits(target, monitors, manualHold)

	disabled, toggleChanged, err := s.cfg.LaptopToggle.Changed()
	if err != nil {
		return err
	}
	toggleChanged = toggleChanged && s.lastMonitorSet == monitorSet && s.lastProfile.Name != ""
	if toggleChanged {
		// Use the saved layout, not a disabled monitor's live (and often zero)
		// geometry. Changing Enabled must not lose its place on the desk.
		target = s.lastProfile
		if saved, loadErr := s.store.Load(target.Name); loadErr == nil {
			target = saved
		}
		target, err = setLaptopDisplay(target, monitors, !disabled)
		if err != nil {
			return fmt.Errorf("laptop display toggle: %w", err)
		}
	}

	effective := s.bindModelMatches(target, monitors, profiles)
	effective = profile.ExtendConnected(effective, monitors)
	defer func() {
		if resultErr == nil || errors.Is(resultErr, errIncompleteWake) {
			s.fallbacks.observeApplied()
		}
	}()
	if s.cfg.PowerAwareRefresh && !manualHold && !toggleChanged {
		if battery, known := s.batteryState(); known {
			effective = profile.WithPowerRefresh(effective, monitors, battery)
		}
	}
	if lidState == lid.Closed {
		adjusted, adjustment := profile.ApplyClosedLidPolicy(effective, monitors)
		effective = adjusted
		if adjustment.Applied {
			disabled := strings.Join(adjustment.DisabledOutputNames, ",")
			if disabled == "" {
				disabled = "already disabled"
			}
			workspaceTarget := adjustment.WorkspaceTargetName
			if workspaceTarget == "" {
				workspaceTarget = "none"
			}
			s.cfg.Logf(
				"lid closed: forced internal outputs off (%s), workspace target=%s retargeted=%d",
				disabled,
				workspaceTarget,
				adjustment.RetargetedWorkspaces,
			)
		}
	}

	effective = s.fallbacks.apply(effective, monitors)
	effective = profile.Oriented(effective, s.rotation.turn())
	effective, litPanels := profile.KeepBuiltInPanelOn(effective, monitors)
	if len(litPanels) > 0 {
		s.cfg.Logf("no external display shows a picture; keeping %s on until one does", strings.Join(litPanels, ", "))
	}

	if !toggleChanged && s.applied.matches(effective, monitors, rules) {
		s.lastSeenHash = hash
		_, err := s.cfg.LaptopToggle.Sync(effective, monitors)
		if err == nil && s.wakeIncomplete(effective, monitors) {
			return errIncompleteWake
		}
		return err
	}
	if s.rejected.matches(effective, monitors, rules) {
		return errAutomaticApplyRejected
	}
	s.rejected = nil
	if manualHold {
		s.cfg.Logf("restoring manually selected profile %q after an external change", target.Name)
	}

	engine := s.engine
	engine.TolerateModeless = len(litPanels) > 0
	snapshot, err := engine.Apply(ctx, effective, monitors)
	if err != nil {
		if s.fallbacks.restoreFailed() {
			s.cfg.Logf("saved settings rejected; restoring the fallback before a later retry")
			return applyQueryError(err)
		}
		// Displays the apply left enabled but without a mode count toward
		// stepping them down on a later attempt.
		if after, queryErr := s.queryMonitors(ctx); queryErr == nil {
			if s.recoverStaleCRTC(ctx, after) {
				return applyQueryError(err)
			}
			s.fallbacks.observeFailedApply(effective, after)
			// Pause only once the rollback is known to have restored the
			// previous config. A failed restore can leave the rejected file
			// on disk for the next reload, so keep recovering instead.
			if errors.Is(err, apply.ErrVerificationFailed) && !errors.Is(err, apply.ErrRollbackFailed) &&
				intendedOutputsUsable(effective, after) {
				if afterRules, rulesErr := s.queryWorkspaceRules(ctx); rulesErr == nil {
					s.rejected = rememberRejected(effective, after, afterRules)
					s.cfg.Logf("automatic layout rejected; keeping the usable restored layout until displays, workspace rules or the requested layout change")
					return errors.Join(errAutomaticApplyRejected, err)
				}
			}
		}
		return applyQueryError(err)
	}
	if toggleChanged {
		if err := profileio.SaveWithSidecars(s.store, target); err != nil {
			restoreCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return errors.Join(err, s.engine.Revert(restoreCtx, snapshot))
		}
		if manualHold {
			s.setManualOverride(monitorSet, target)
		}
		s.cfg.Logf("saved Laptop Display toggle in profile %q", target.Name)
	}
	s.lastProfile, s.lastMonitorSet = target, monitorSet
	s.lastLidState = lidState

	appliedHash := hash
	appliedMonitors, err := s.queryMonitors(ctx)
	if err != nil {
		s.applied = nil
		s.cfg.Logf("refresh monitors after apply failed: %v", err)
	} else {
		appliedHash = profile.MonitorStateHash(appliedMonitors)
		s.applied = rememberApplied(effective, appliedMonitors)
		s.restoreWorkspaces(ctx, effective, appliedMonitors)
	}

	s.lastSeenHash = appliedHash
	s.cfg.Logf("applied profile: %s", target.Name)
	s.signalChange()
	if (err != nil && s.wakeRequested.Load()) || (err == nil && s.wakeIncomplete(effective, appliedMonitors)) {
		return errIncompleteWake
	}
	return nil
}

// Only an explicit resume/lid-open request may wake a sleeping display. Check
// the intended outputs, so a deliberately disabled output cannot keep waking
// the others. One lit panel does not mean every output has received the wake.
func (s *Service) wakeIncomplete(target profile.Profile, monitors []hypr.Monitor) bool {
	if !s.wakeRequested.Load() {
		return false
	}
	resolver := profile.NewMonitorResolver(monitors)
	for _, output := range target.Outputs {
		monitor, ok := resolver.ResolveOutput(output)
		if ok && output.Enabled && !monitor.Disabled && !monitor.DPMSStatus && !isSyntheticMonitor(monitor) {
			return true
		}
	}
	return false
}

func (s *Service) SetNotifier(notify func()) {
	s.notifyMu.Lock()
	s.notify = notify
	s.notifyMu.Unlock()
}

func (s *Service) signalChange() {
	s.notifyMu.RLock()
	notify := s.notify
	s.notifyMu.RUnlock()
	if notify != nil {
		notify()
	}
}

func (s *Service) setManualOverride(monitorSet string, chosen profile.Profile) {
	s.manualMu.Lock()
	s.manualSet = monitorSet
	s.manualProfile = chosen
	s.manualMu.Unlock()
}

func (s *Service) clearManualOverride() {
	s.manualMu.Lock()
	s.manualSet = ""
	s.manualProfile = profile.Profile{}
	s.manualMu.Unlock()
}

// bindModelMatches places the target's saved displays on connected units of
// the same make and model that no saved profile knows exactly. Run it after
// anything that saves target, which must stay the profile as saved.
func (s *Service) bindModelMatches(target profile.Profile, monitors []hypr.Monitor, profiles []profile.Profile) profile.Profile {
	if profiles == nil {
		listed, err := s.store.List()
		if err != nil {
			s.cfg.Logf("list profiles for model matching: %v", err)
			return target
		}
		profiles = listed
	}
	bound, matches := profile.BindModelMatches(target, monitors, profiles)
	for _, match := range matches {
		s.cfg.Logf("profile %q: %s takes the place of saved display %s (same model, different unit; saved calibration not applied)",
			target.Name, match.Monitor.Name, match.OutputKey)
	}
	return bound
}

// manualOverride returns the profile a person chose by hand. The choice holds
// until the monitor set changes, and it is a profile rather than a flag so the
// daemon can put it back when something else moves the displays.
// importPanelEdits folds edits from Omarchy's display panel into the saved
// profile, so reconciling keeps what the user just chose instead of reverting it.
func (s *Service) importPanelEdits(target profile.Profile, monitors []hypr.Monitor, manualHold bool) profile.Profile {
	changes, err := s.cfg.PanelSettings.Changes()
	if err != nil {
		s.cfg.Logf("read Omarchy panel settings: %v", err)
		return target
	}
	if len(changes) == 0 {
		return target
	}
	if _, err := s.store.Load(target.Name); err != nil {
		s.cfg.Logf("Omarchy panel edit left to the live layout: no saved profile for it")
		return target
	}
	updated, imported, skipped, absent := omarchywatch.ImportPanelEdits(target, monitors, changes)
	s.cfg.PanelSettings.Hold(absent)
	for _, reason := range skipped {
		s.cfg.Logf("Omarchy panel edit skipped: %s", reason)
	}
	if len(imported) == 0 {
		return target
	}
	if err := s.store.Save(updated); err != nil {
		s.cfg.Logf("save Omarchy panel edit: %v", err)
		return target
	}
	if manualHold {
		s.manualMu.Lock()
		s.manualProfile = updated
		s.manualMu.Unlock()
	}
	s.cfg.Logf("imported Omarchy panel edit into profile %q: %s", updated.Name, strings.Join(imported, ","))
	return updated
}

// monitorTriggerDelay gives real hotplug events the short wait. Every other
// trigger keeps the full debounce.
func monitorTriggerDelay(reason string, cfg Config) time.Duration {
	if strings.HasPrefix(reason, string(hypr.EventMonitorAdded)) || strings.HasPrefix(reason, string(hypr.EventMonitorRemoved)) {
		return cfg.HotplugDebounce
	}
	return cfg.Debounce
}

func (s *Service) manualOverride(monitorSet string) (profile.Profile, bool) {
	s.manualMu.Lock()
	defer s.manualMu.Unlock()
	if s.manualSet == "" {
		return profile.Profile{}, false
	}
	if s.manualSet != monitorSet {
		s.manualSet = ""
		s.manualProfile = profile.Profile{}
		return profile.Profile{}, false
	}
	return s.manualProfile, true
}

// allDisabledFallbackProfile is the last line of defense against a machine with
// nowhere to draw. A saved layout writes "enable this external" and "disable the
// built-in panel" into the same generated config, but only the first half is
// conditional: a rule for an absent output does nothing, while the disable
// applies regardless. Boot that layout without its external attached and every
// display is off, before anything gets a chance to match a better profile.
//
// It prefers the built-in panel, which is the one display a laptop always has,
// and otherwise switches on whatever is still connected. Giving up when there is
// no built-in panel would leave a desktop just as stuck.
func allDisabledFallbackProfile(monitors []hypr.Monitor) (profile.Profile, bool) {
	if len(monitors) == 0 {
		return profile.Profile{}, false
	}

	rescueIndex := -1
	for idx, monitor := range monitors {
		if !monitor.Disabled {
			return profile.Profile{}, false
		}
		if rescueIndex < 0 || (!monitors[rescueIndex].IsInternal() && monitor.IsInternal()) {
			rescueIndex = idx
		}
	}
	if rescueIndex < 0 {
		return profile.Profile{}, false
	}

	fallback := profile.FromMonitors("internal-fallback", monitors)
	internalKey := hypr.MonitorOutputKey(monitors[rescueIndex], hypr.MonitorMatchCounts(monitors))
	for idx := range fallback.Outputs {
		fallback.Outputs[idx].Enabled = fallback.Outputs[idx].Key == internalKey
		fallback.Outputs[idx].MirrorOf = ""
		if fallback.Outputs[idx].Key != internalKey {
			continue
		}
		fallback.Outputs[idx].X = 0
		fallback.Outputs[idx].Y = 0
		if fallback.Outputs[idx].Scale <= 0 {
			fallback.Outputs[idx].Scale = 1
		}
	}
	fallback.Workspaces = profile.WorkspaceSettings{}
	fallback.Normalize()
	return fallback, true
}
