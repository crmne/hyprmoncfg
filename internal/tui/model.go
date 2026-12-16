package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/crmne/hyprmoncfg/internal/apply"
	"github.com/crmne/hyprmoncfg/internal/appstatus"
	"github.com/crmne/hyprmoncfg/internal/hypr"
	"github.com/crmne/hyprmoncfg/internal/ipc"
	"github.com/crmne/hyprmoncfg/internal/lid"
	"github.com/crmne/hyprmoncfg/internal/omarchywatch"
	"github.com/crmne/hyprmoncfg/internal/profile"
	"github.com/crmne/hyprmoncfg/internal/profileio"
	"github.com/crmne/hyprmoncfg/internal/scaling"
)

type uiMode int

const (
	modeMain uiMode = iota
	modeSave
	modeSaveConfirm
	modeConfirm
	modeModePicker
	modeNumericInput
	modeProfileExecInput
	modeProfileRenameInput
	modeKeybindings
	modeDeleteConfirm
)

type mainTab int

const (
	tabLayout mainTab = iota
	tabWorkspaces
	tabProfiles
)

type layoutFocus int

const (
	layoutFocusCanvas layoutFocus = iota
	layoutFocusInspector
)

type inspectorTab int

const (
	inspectorTabDisplay inspectorTab = iota
	inspectorTabColor
)

type refreshMsg struct {
	monitors        []hypr.Monitor
	profiles        []profile.Profile
	workspaceRules  []hypr.WorkspaceRule
	workspaces      []hypr.WorkspaceState
	lidState        lid.State
	daemonOK        bool
	daemonUnknown   bool
	daemonVersion   string
	profileOverride string
	// fallbacks maps connector names to displays the daemon runs below
	// their saved settings.
	fallbacks      map[string]appstatus.MonitorFallback
	rotation       *appstatus.Rotation
	daemonPriority bool
	// daemonRenames reports a daemon with rename_profile.
	daemonRenames bool
	daemonClient  *ipc.Client
	background    bool
	err           error
}

type saveMsg struct {
	name       string
	err        error
	profileTab bool
}

type deleteMsg struct {
	name string
	err  error
}

type renameMsg struct {
	name    string
	newName string
	err     error
}

type applyMsg struct {
	profile       profile.Profile
	snapshot      apply.RevertState
	transactionID string
	deadline      time.Time
	remote        bool
	err           error
}

type daemonRestartMsg struct {
	err error
}

type profileAutoMsg struct {
	enabled bool
	err     error
}

type revertMsg struct {
	err    error
	reason string
}

type openURLMsg struct {
	label string
	url   string
	err   error
}

type clearToastMsg struct {
	token int
}

type clearSnapMsg struct {
	token int
}

type tickMsg time.Time

type pendingApply struct {
	profile       profile.Profile
	snapshot      apply.RevertState
	transactionID string
	deadline      time.Time
	// total is the confirmation window as it stood when the preview became
	// live, so the countdown meter can show how much of it is left.
	total  time.Duration
	remote bool
}

type pendingRevertGuard struct {
	mu       sync.Mutex
	armed    bool
	snapshot apply.RevertState
	inFlight int
	idle     chan struct{}
}

type pendingRemoteGuard struct {
	mu            sync.Mutex
	armed         bool
	transactionID string
	inFlight      int
	idle          chan struct{}
}

type toastState struct {
	message string
	err     bool
	token   int
}

type editableOutput struct {
	Key               string
	MatchKey          string
	Name              string
	Description       string
	Make              string
	Model             string
	Serial            string
	PhysicalWidth     int
	PhysicalHeight    int
	Enabled           bool
	Modes             []string
	HardwareModes     []string
	ModeIndex         int
	ModeUnsupported   bool
	Width             int
	Height            int
	Refresh           float64
	X                 int
	Y                 int
	Scale             float64
	VRR               int
	Transform         int
	RotationAuto      bool
	RotationUpright   int
	Focused           bool
	DPMSStatus        bool
	IsInternal        bool
	MirrorOf          string
	ActiveWorkspace   string
	Bitdepth          int
	CM                string
	SDRBrightness     float64
	SDRSaturation     float64
	SDRMinLuminance   float64
	SDRMaxLuminance   int
	MinLuminance      float64
	MaxLuminance      int
	SupportsWideColor int
	SupportsHDR       int
	MaxAvgLuminance   int
	SDREOTF           string
	ICC               string
}

type canvasCell struct {
	ch   rune
	fg   string
	bg   string
	bold bool
}

type canvasCardColors struct {
	bg     string
	border string
	fg     string
	muted  string
}

type snapEdge int

const (
	snapEdgeLeft snapEdge = iota
	snapEdgeRight
	snapEdgeTop
	snapEdgeBottom
)

type snapDirection int

const (
	snapDirectionLeft snapDirection = iota
	snapDirectionRight
	snapDirectionUp
	snapDirectionDown
)

type snapMark struct {
	OutputIndex int
	Edge        snapEdge
}

type snapHintState struct {
	Token int
	Marks []snapMark
}

type snapAxisCandidate struct {
	pos   int
	dist  int
	marks []snapMark
}

type snapAnalysis struct {
	x snapAxisCandidate
	y snapAxisCandidate
}

type workspaceEditor struct {
	PersistAll              bool
	Enabled                 bool
	Strategy                profile.WorkspaceStrategy
	MaxWorkspaces           int
	SlotsPerDisplay         int
	GroupSize               int
	LastSequentialGroupSize int
	MonitorOrder            []string
	Rules                   []profile.WorkspaceRule
	ManualRulesInitialized  bool
	SelectedField           int
	SelectedOrder           int
}

type Model struct {
	client  *hypr.Client
	store   *profile.Store
	engine  apply.Engine
	ipc     *ipc.Client
	openURL func(string) error

	styles styles

	mode        uiMode
	tab         mainTab
	layoutFocus layoutFocus

	monitors       []hypr.Monitor
	profiles       []profile.Profile
	workspaceRules []hypr.WorkspaceRule
	workspaces     []hypr.WorkspaceState
	lidState       lid.State

	editOutputs       []editableOutput
	workspaceEdit     workspaceEditor
	selectedOutput    int
	inspectorField    int
	inspectorTab      inspectorTab
	selectedProfile   int
	deleteProfileName string

	pending       *pendingApply
	revertGuard   *pendingRevertGuard
	remoteGuard   *pendingRemoteGuard
	saveDialog    *saveDialogState
	saveOverwrite string
	picker        *modePickerState
	input         *numericInputState
	execInput     *profileExecInputState
	renameInput   *profileRenameState
	drag          *canvasDragState
	toast         *toastState
	snap          *snapHintState
	snapSeq       int
	toastSeq      int

	resetRequested        bool
	status                string
	statusErr             bool
	dirty                 bool
	draftSaved            bool
	draftProfileName      string
	matchedProfileName    string
	activeProfileName     string
	draftExec             string
	disableUnknownOutputs bool
	daemonOK              bool
	daemonVersion         string
	profileOverride       string
	fallbacks             map[string]appstatus.MonitorFallback
	// rotation is the daemon's automatic rotation, nil without a daemon
	// that supports it.
	rotation *appstatus.Rotation
	// calibrateOnAuto is set when an edit switched a panel from a fixed
	// rotation to Auto; Update then records the position as upright.
	calibrateOnAuto    bool
	daemonPriority     bool
	priorityPending    bool
	daemonRenames      bool
	profileModePending bool
	refreshInFlight    bool
	applying           bool
	quitAfterApply     bool
	quitAfterRevert    bool

	width  int
	height int

	// now is the clock for preview countdowns; nil means time.Now.
	now func() time.Time

	layoutErr error
}

func (m Model) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

const defaultWorkspaceGroupSize = 3

func NewModel(client *hypr.Client, store *profile.Store, monitorsConfPath string, hyprlandConfigPath string) Model {
	return Model{
		client: client,
		store:  store,
		engine: apply.Engine{
			Client:             client,
			WakeConfig:         omarchywatch.NewWakeConfig(),
			MonitorsConfPath:   monitorsConfPath,
			HyprlandConfigPath: hyprlandConfigPath,
			Logf: func(format string, args ...any) {
				fmt.Fprintf(os.Stderr, format, args...)
			},
		},
		openURL:     openExternalURL,
		revertGuard: &pendingRevertGuard{},
		styles:      newStyles(),
		mode:        modeMain,
		tab:         tabLayout,
		layoutFocus: layoutFocusCanvas,
		status:      "Loading Hyprland state...",
		workspaceEdit: workspaceEditor{
			Strategy:                profile.DefaultWorkspaceStrategy(),
			MaxWorkspaces:           9,
			GroupSize:               defaultWorkspaceGroupSize,
			LastSequentialGroupSize: defaultWorkspaceGroupSize,
		},
	}
}

func NewModelWithIPC(client *hypr.Client, store *profile.Store, monitorsConfPath string, hyprlandConfigPath string, ipcClient *ipc.Client) Model {
	model := NewModel(client, store, monitorsConfPath, hyprlandConfigPath)
	model.ipc = ipcClient
	model.remoteGuard = &pendingRemoteGuard{}
	model.daemonOK = ipcClient != nil
	return model
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.refreshCmd(false), tickCmd())
}

// Update handles a message, then records the device's position as upright
// when the message switched a panel from a fixed rotation to Auto.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	var model *Model
	switch value := next.(type) {
	case Model:
		model = &value
	case *Model:
		model = value
	default:
		return next, cmd
	}
	if !model.calibrateOnAuto {
		return next, cmd
	}
	model.calibrateOnAuto = false
	return *model, tea.Batch(cmd, model.calibrateForAutoCmd())
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.picker != nil {
			m.picker.List.SetSize(m.modePickerWidth(), m.modePickerHeight())
		}
		if m.saveDialog != nil {
			m.saveDialog.List.SetSize(m.saveDialogListWidth(), clampInt(defaultHeight(m.height)-18, 3, 10))
			m.saveDialog.Input.SetWidth(m.saveDialogInputWidth())
		}
		if m.input != nil {
			m.input.Input.SetWidth(m.numericInputWidthFor(m.input.Kind))
		}
		if m.execInput != nil {
			m.execInput.Input.SetWidth(clampInt(m.modalMaxWidth()-16, 24, 72))
		}
		if m.renameInput != nil {
			m.renameInput.Input.SetWidth(clampInt(m.modalMaxWidth()-16, 24, 72))
		}
		return m, nil

	case refreshMsg:
		m.refreshInFlight = false
		if msg.daemonClient != nil {
			if m.ipc != nil {
				_ = m.ipc.Close()
			}
			m.ipc = msg.daemonClient
		}
		if !msg.daemonUnknown {
			m.daemonOK = msg.daemonOK
			m.daemonVersion = msg.daemonVersion
			m.profileOverride = msg.profileOverride
			m.fallbacks = msg.fallbacks
			m.rotation = msg.rotation
			m.daemonPriority = msg.daemonPriority
			m.daemonRenames = msg.daemonRenames
		}
		if msg.err != nil {
			m.setStatusErr(msg.err.Error())
			return m, nil
		}

		prevSig := m.liveConfigSignature()
		nextSig := liveConfigSignature(msg.monitors, msg.lidState)
		liveChanged := prevSig != nextSig
		wasDirty := m.dirty

		m.monitors = msg.monitors
		m.profiles = msg.profiles
		m.workspaceRules = msg.workspaceRules
		m.workspaces = msg.workspaces
		m.lidState = msg.lidState

		reloadLive := len(m.editOutputs) == 0 || liveChanged || (!msg.background && !m.dirty)
		if reloadLive {
			m.loadLiveState()
			if liveChanged && wasDirty {
				m.markClean()
				m.setStatusOK("Monitor configuration changed. Reloaded live state.")
				m.syncSelections()
				return m, nil
			}
		}
		m.syncSelections()
		if !msg.background {
			m.status = ""
		}
		return m, nil

	case saveMsg:
		if msg.profileTab {
			m.priorityPending = false
		}
		if msg.err != nil {
			m.quitAfterApply = false
			m.setStatusErr(msg.err.Error())
			m.mode = modeMain
			return m, nil
		}
		if msg.profileTab {
			m.setStatusOK(fmt.Sprintf("Saved profile %q", msg.name))
			return m, m.refreshCmd(false)
		}
		action := saveActionOnly
		if m.saveDialog != nil {
			action = m.saveDialog.Action
		}
		m.saveDialog = nil
		m.saveOverwrite = ""
		m.draftProfileName = msg.name
		m.matchedProfileName = msg.name
		m.draftSaved = true
		m.mode = modeMain
		m.quitAfterApply = false
		if action == saveActionCancel {
			m.setStatusOK("Save cancelled")
			return m, nil
		}
		if action == saveActionSaveQuit {
			m.quitAfterApply = true
			m.applying = true
			return m, m.applyCmd(m.currentProfile(msg.name))
		}
		if action == saveActionApply {
			m.applying = true
			return m, tea.Batch(
				m.refreshCmd(false),
				m.applyCmd(m.currentProfile(msg.name)),
			)
		}
		m.setStatusOK(fmt.Sprintf("Saved profile %q", msg.name))
		return m, m.refreshCmd(false)

	case rotationLockMsg:
		if msg.err != nil {
			m.setStatusErr(msg.err.Error())
			return m, nil
		}
		if m.rotation != nil {
			m.rotation.Locked = msg.locked
		}
		if msg.locked {
			m.setStatusOK("Rotation locked")
		} else {
			m.setStatusOK("Rotation follows the device again")
		}
		return m, nil

	case rotationCalibrateMsg:
		if msg.err != nil {
			m.setStatusErr(msg.err.Error())
			return m, nil
		}
		m.setStatusOK("This position now counts as upright")
		return m, nil

	case daemonRestartMsg:
		if msg.err != nil {
			m.setStatusErr(msg.err.Error())
			return m, nil
		}
		m.setStatusOK("Daemon restarted")
		return m, m.refreshCmd(true)

	case profileAutoMsg:
		m.profileModePending = false
		if msg.err != nil {
			m.setStatusErr(msg.err.Error())
			return m, nil
		}
		if msg.enabled {
			m.profileOverride = ""
			m.setStatusOK("Automatic profile selection on")
		} else {
			m.profileOverride = m.activeProfileName
			m.setStatusOK("Automatic profile selection off")
		}
		return m, m.refreshCmd(false)

	case clearSnapMsg:
		if m.snap != nil && msg.token == m.snap.Token {
			m.snap = nil
		}
		return m, nil

	case clearToastMsg:
		if m.toast != nil && msg.token == m.toast.token {
			m.toast = nil
		}
		return m, nil

	case deleteMsg:
		if msg.err != nil {
			m.setStatusErr(msg.err.Error())
			return m, nil
		}
		if strings.EqualFold(strings.TrimSpace(msg.name), strings.TrimSpace(m.draftProfileName)) {
			m.draftProfileName = ""
			m.draftExec = ""
		}
		if strings.EqualFold(strings.TrimSpace(msg.name), strings.TrimSpace(m.matchedProfileName)) {
			m.matchedProfileName = ""
		}
		m.setStatusOK(fmt.Sprintf("Deleted profile %q", msg.name))
		m.selectedProfile = clampIndex(m.selectedProfile, len(m.profiles))
		return m, m.refreshCmd(false)

	case renameMsg:
		if msg.err != nil {
			m.setStatusErr(msg.err.Error())
			return m, nil
		}
		m.followProfileRename(msg.name, msg.newName)
		m.setStatusOK(fmt.Sprintf("Renamed profile %q to %q", msg.name, msg.newName))
		return m, m.refreshCmd(false)

	case applyMsg:
		m.applying = false
		if msg.err != nil {
			if m.quitAfterRevert {
				m.quitAfterRevert = false
				m.quitAfterApply = false
				return m, tea.Quit
			}
			m.quitAfterApply = false
			m.setStatusErr(msg.err.Error())
			m.mode = modeMain
			return m, nil
		}
		deadline := msg.deadline
		if deadline.IsZero() {
			deadline = m.clock().Add(apply.DefaultPreviewTimeout)
		}
		m.pending = &pendingApply{
			profile:       msg.profile,
			snapshot:      msg.snapshot,
			transactionID: msg.transactionID,
			deadline:      deadline,
			total:         deadline.Sub(m.clock()),
			remote:        msg.remote,
		}
		if msg.remote {
			m.armPendingRemote(msg.transactionID)
		} else {
			m.armPendingRevert(msg.snapshot)
		}
		m.mode = modeConfirm
		m.statusErr = false
		m.status = fmt.Sprintf("%s applied. Changes are live until you confirm or revert.", targetLabel(msg.profile.Name))
		if m.quitAfterRevert {
			return m, m.revertCmd(*m.pending, "quit")
		}
		return m, tickCmd()

	case revertMsg:
		quitAfterRevert := m.quitAfterRevert
		m.quitAfterRevert = false
		if msg.err != nil {
			m.mode = modeConfirm
			if m.pending != nil {
				m.pending.deadline = m.clock().Add(apply.DefaultPreviewTimeout)
				m.pending.total = apply.DefaultPreviewTimeout
			}
			m.setStatusErr(fmt.Sprintf("Revert failed: %v", msg.err))
			return m, nil
		}
		m.mode = modeMain
		m.pending = nil
		m.quitAfterApply = false
		m.disarmPendingRevert()
		m.disarmPendingRemote()
		m.markClean()
		m.draftProfileName = ""
		m.matchedProfileName = ""
		m.draftExec = ""
		m.setStatusOK("Configuration reverted: " + msg.reason)
		if quitAfterRevert {
			return m, tea.Quit
		}
		return m, m.refreshCmd(false)

	case openURLMsg:
		if msg.err != nil {
			m.setStatusErr(fmt.Sprintf("Failed to open %s link: %v", msg.label, msg.err))
		}
		return m, nil

	case tickMsg:
		if m.mode == modeConfirm && m.pending != nil {
			if m.clock().After(m.pending.deadline) {
				return m, m.revertCmd(*m.pending, "timeout")
			}
		}
		cmds := []tea.Cmd{tickCmd()}
		if !m.refreshInFlight {
			m.refreshInFlight = true
			cmds = append(cmds, m.refreshCmd(true))
		}
		return m, tea.Batch(cmds...)

	case tea.KeyPressMsg:
		switch m.mode {
		case modeSave:
			return m.updateSaveKeys(msg)
		case modeSaveConfirm:
			return m.updateSaveConfirmKeys(msg)
		case modeDeleteConfirm:
			name := m.deleteProfileName
			if msg.String() == "y" {
				m.mode, m.deleteProfileName = modeMain, ""
				return m, m.deleteCmd(name)
			}
			if msg.String() == "esc" || msg.String() == "n" || msg.String() == "enter" {
				m.mode, m.deleteProfileName = modeMain, ""
			}
			return m, nil
		case modeConfirm:
			return m.updateConfirmKeys(msg)
		case modeModePicker:
			return m.updateModePickerKeys(msg)
		case modeNumericInput:
			return m.updateNumericInputKeys(msg)
		case modeProfileExecInput:
			return m.updateProfileExecInputKeys(msg)
		case modeProfileRenameInput:
			return m.updateProfileRenameKeys(msg)
		case modeKeybindings:
			if msg.String() == "ctrl+c" {
				return m, tea.Quit
			}
			m.mode = modeMain
			return m, nil
		default:
			return m.updateMainKeys(msg)
		}

	case tea.PasteMsg:
		// Bubble Tea v1 delivered a paste as a key press; it still types
		// into whichever text field is open.
		cmd := m.editTextInput(msg)
		return m, cmd

	case tea.MouseMsg:
		if event, ok := mouseEventFrom(msg); ok {
			return m.updateMouse(event)
		}
		return m, nil
	}

	// Forward unhandled messages (e.g. cursor blinks) to the active text input.
	switch m.mode {
	case modeSave:
		if m.saveDialog != nil {
			var cmd tea.Cmd
			m.saveDialog.Input, cmd = m.saveDialog.Input.Update(msg)
			return m, cmd
		}
	case modeNumericInput:
		if m.input != nil {
			var cmd tea.Cmd
			m.input.Input, cmd = m.input.Input.Update(msg)
			return m, cmd
		}
	case modeProfileExecInput:
		if m.execInput != nil {
			var cmd tea.Cmd
			m.execInput.Input, cmd = m.execInput.Input.Update(msg)
			return m, cmd
		}
	case modeProfileRenameInput:
		if m.renameInput != nil {
			var cmd tea.Cmd
			m.renameInput.Input, cmd = m.renameInput.Input.Update(msg)
			return m, cmd
		}
	}

	return m, nil
}

func (m Model) updateMainKeys(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q":
		if m.applying {
			m.quitAfterRevert = true
			m.statusErr = false
			m.status = "Waiting for apply to finish, then restoring the previous configuration..."
			return m, nil
		}
		if m.dirty {
			return m.openQuitSaveDialog()
		}
		return m, tea.Quit
	case "1":
		m.tab = tabLayout
		return m, nil
	case "2":
		m.tab = tabWorkspaces
		if m.workspaceEdit.Strategy == profile.WorkspaceStrategyManual && !m.workspaceEdit.ManualRulesInitialized {
			m.workspaceEdit.Rules = m.materializeManualWorkspaceRules()
			m.workspaceEdit.ManualRulesInitialized = len(m.workspaceEdit.Rules) > 0
			if m.workspaceEdit.ManualRulesInitialized {
				m.markDirty()
			}
		}
		return m, nil
	case "3":
		m.tab = tabProfiles
		return m, nil
	case "?":
		m.mode = modeKeybindings
		return m, nil
	case "R":
		return m, m.restartDaemonCmd()
	case "L":
		return m, m.toggleRotationLockCmd()
	case "C":
		return m, m.calibrateRotationCmd()
	case "U":
		m.disableUnknownOutputs = !m.disableUnknownOutputs
		m.markDirty()
		if m.disableUnknownOutputs {
			m.setStatusOK("Displays outside this profile will be disabled (save to keep)")
		} else {
			m.setStatusOK("New displays will extend the layout to the right (save to keep)")
		}
		return m, nil
	case "r":
		// Rename takes r on Profiles; the other tabs still reset.
		if m.tab == tabProfiles && m.renameAvailable() {
			return m.updateProfileKeys(msg)
		}
		m.resetRequested = true
		m.draftProfileName = ""
		m.matchedProfileName = ""
		m.draftExec = ""
		m.markClean()
		return m, m.refreshCmd(false)
	case "s":
		if m.tab == tabProfiles {
			if len(m.profiles) == 0 {
				m.setStatusErr("No profiles to save")
				return m, nil
			}
			return m, m.saveProfileCmd(m.profiles[m.selectedProfile])
		}
		return m.openSaveDialog()
	case "a":
		if m.applying {
			m.setStatusErr("A configuration is already being applied")
			return m, nil
		}
		if m.tab == tabProfiles {
			if len(m.profiles) == 0 {
				m.setStatusErr("No profiles available")
				return m, nil
			}
			m.applying = true
			target := m.profiles[m.selectedProfile]
			return m, m.applyCmd(target)
		}
		m.applying = true
		return m, m.applyCmd(m.currentProfile("draft"))
	}

	switch m.tab {
	case tabLayout:
		return m.updateLayoutKeys(msg)
	case tabProfiles:
		return m.updateProfileKeys(msg)
	case tabWorkspaces:
		return m.updateWorkspaceKeys(msg)
	default:
		return m, nil
	}
}

func (m *Model) updateLayoutKeys(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if len(m.editOutputs) == 0 {
		return m, nil
	}

	switch msg.String() {
	case "tab":
		m.cycleLayoutPane(1)
		return m, nil
	case "shift+tab":
		m.cycleLayoutPane(-1)
		return m, nil
	case "0":
		m.moveSelectedOutputToOrigin()
		return m, nil
	case "[":
		m.selectedOutput = clampIndex(m.selectedOutput-1, len(m.editOutputs))
		return m, nil
	case "]":
		m.selectedOutput = clampIndex(m.selectedOutput+1, len(m.editOutputs))
		return m, nil
	}

	if m.layoutFocus == layoutFocusCanvas {
		if direction, ok := layoutSnapDirection(msg.String()); ok {
			return m, m.snapSelectedOutput(direction)
		}
		if dx, dy, ok := layoutMoveDelta(msg.String()); ok {
			return m, m.nudgeSelectedOutput(dx, dy, 24)
		}
		switch msg.String() {
		case "space":
			m.toggleSelectedOutput()
			return m, nil
		case "enter":
			m.layoutFocus = layoutFocusInspector
			m.normalizeInspectorField()
			return m, nil
		default:
			return m, nil
		}
	}

	switch msg.String() {
	case "up", "k":
		m.moveInspectorField(-1)
	case "down", "j":
		m.moveInspectorField(1)
	case "left", "h", "-", "_":
		m.adjustInspectorField(-1)
	case "right", "l", "+", "=":
		m.adjustInspectorField(1)
	case "shift+left", "shift+right":
		// Position fields take single-pixel steps; everything else steps as usual.
		delta := 1
		if msg.String() == "shift+left" {
			delta = -1
		}
		if m.inspectorField == 7 || m.inspectorField == 8 {
			m.nudgeInspectorPosition(delta)
		} else {
			m.adjustInspectorField(delta)
		}
	case "space", "enter":
		return m, m.activateInspectorField()
	default:
		return m, nil
	}

	return m, nil
}

func (m Model) updateProfileKeys(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "+", "-":
		if m.selectedProfile < 0 || m.selectedProfile >= len(m.profiles) || m.applying || m.priorityPending || m.dirty || (m.ipc != nil && !m.daemonPriority) {
			return m, nil
		}
		p := m.profiles[m.selectedProfile]
		value := p.Priority + 1
		if msg.String() == "-" {
			value = p.Priority - 1
		}
		if value < -100 || value > 100 {
			return m, nil
		}
		m.priorityPending = true
		return m, func() tea.Msg {
			var err error
			if m.ipc != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err = m.ipc.SetPriority(ctx, p.Name, value)
			} else {
				err = m.store.SetPriority(p.Name, value)
			}
			return saveMsg{name: p.Name, err: err, profileTab: true}
		}
	case "space":
		return m.toggleProfileAutomatic()
	case "up", "k":
		m.selectedProfile = clampIndex(m.selectedProfile-1, len(m.profiles))
	case "down", "j":
		m.selectedProfile = clampIndex(m.selectedProfile+1, len(m.profiles))
	case "e":
		if len(m.profiles) == 0 {
			m.setStatusErr("No profiles to edit")
			return m, nil
		}
		return m, m.openProfileExecInput()
	case "d":
		if len(m.profiles) == 0 {
			m.setStatusErr("No profiles to delete")
			return m, nil
		}
		m.mode, m.deleteProfileName = modeDeleteConfirm, m.profiles[m.selectedProfile].Name
		return m, nil
	case "r":
		if len(m.profiles) == 0 {
			m.setStatusErr("No profiles to rename")
			return m, nil
		}
		cmd := m.openProfileRename()
		return m, cmd
	case "enter":
		if len(m.profiles) == 0 {
			m.setStatusErr("No profiles available")
			return m, nil
		}
		if m.applying {
			m.setStatusErr("A configuration is already being applied")
			return m, nil
		}
		m.applying = true
		return m, m.applyCmd(m.profiles[m.selectedProfile])
	case "l":
		if len(m.profiles) == 0 {
			m.setStatusErr("No profiles to load")
			return m, nil
		}
		m.loadProfile(m.profiles[m.selectedProfile])
		m.tab = tabLayout
	default:
		return m, nil
	}

	return m, nil
}

func (m Model) profileAutomatic() bool {
	return m.daemonOK && strings.TrimSpace(m.profileOverride) == ""
}

func (m Model) toggleProfileAutomatic() (tea.Model, tea.Cmd) {
	if m.ipc == nil || !m.daemonOK {
		m.setStatusErr("Automatic profile selection requires the daemon")
		return m, nil
	}
	if m.profileModePending {
		m.setStatusErr("Profile selection mode is already being updated")
		return m, nil
	}
	if m.applying || m.pending != nil {
		m.setStatusErr("Finish the active profile change first")
		return m, nil
	}

	enabled := !m.profileAutomatic()
	m.profileModePending = true
	if enabled {
		m.setStatusOK("Enabling automatic profile selection...")
	} else {
		m.setStatusOK("Turning off automatic profile selection...")
	}
	return m, m.setProfileAutomaticCmd(enabled)
}

func (m Model) updateWorkspaceKeys(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	inItems := m.workspaceEdit.SelectedField >= len(workspaceFields)
	if inItems {
		m.workspaceEdit.SelectedOrder = m.workspaceEdit.SelectedField - len(workspaceFields)
	}

	switch msg.String() {
	case "up":
		m.moveWorkspaceSelection(-1, true)
		return m, nil
	case "down":
		m.moveWorkspaceSelection(1, true)
		return m, nil
	case "pgup":
		m.moveWorkspaceSelection(-m.workspacePageStep(), false)
		return m, nil
	case "pgdown":
		m.moveWorkspaceSelection(m.workspacePageStep(), false)
		return m, nil
	case "home":
		m.setWorkspaceSelection(0)
		return m, nil
	case "end":
		m.setWorkspaceSelection(m.workspaceItemCount() - 1)
		return m, nil
	case "left", "h", "-", "_":
		if inItems {
			m.adjustWorkspaceItem(-1)
		} else {
			m.adjustWorkspaceField(-1)
		}
	case "right", "l", "+", "=":
		if inItems {
			m.adjustWorkspaceItem(1)
		} else {
			m.adjustWorkspaceField(1)
		}
	case "enter":
		if !inItems && m.workspaceEdit.Enabled {
			switch m.workspaceEdit.SelectedField {
			case 1:
				if m.workspaceEdit.Strategy == profile.WorkspaceStrategyPerDisplay {
					return m, m.openNumericInput(
						numericInputWorkspaceCount,
						-1,
						"Set Workspaces per Display",
						fmt.Sprintf("Type 1-%d. Enter applies. Esc cancels.", profile.PerDisplayBlockSize),
						strconv.Itoa(m.workspaceEdit.settings().PerDisplaySlots()),
					)
				}
				return m, m.openNumericInput(
					numericInputWorkspaceCount,
					-1,
					"Set Workspace Count",
					"Type any positive number. Enter applies. Esc cancels.",
					strconv.Itoa(m.workspaceEdit.MaxWorkspaces),
				)
			case 2:
				if m.workspaceEdit.Strategy == profile.WorkspaceStrategySequential {
					return m, m.openNumericInput(
						numericInputWorkspaceGroupSize,
						-1,
						"Set Workspace Group Size",
						"Type any positive number. Enter applies. Esc cancels.",
						strconv.Itoa(m.workspaceEdit.GroupSize),
					)
				}
			}
		}
		if inItems {
			m.adjustWorkspaceItem(1)
		} else {
			m.adjustWorkspaceField(1)
		}
	case "space":
		if inItems {
			m.adjustWorkspaceItem(1)
		} else {
			m.adjustWorkspaceField(1)
		}
	default:
		return m, nil
	}

	m.markDirty()
	return m, nil
}

func (m Model) updateConfirmKeys(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.pending == nil {
		m.mode = modeMain
		return m, nil
	}

	switch answerKey(msg) {
	case "ctrl+c", "q":
		m.quitAfterRevert = true
		return m, m.revertCmd(*m.pending, "quit")
	case "y", "enter":
		var toastCmd tea.Cmd

		p := m.pending.profile
		confirmErr := m.confirmPending(*m.pending)
		if confirmErr != nil && m.pending.remote {
			if errors.Is(confirmErr, ipc.ErrTransactionUnavailable) {
				m.mode = modeMain
				m.pending = nil
				m.disarmPendingRemote()
				m.markClean()
				m.draftProfileName = ""
				m.matchedProfileName = ""
				m.draftExec = ""
				m.setStatusOK("Configuration reverted: confirmation timeout")
				return m, m.refreshCmd(false)
			}
			m.setStatusErr(fmt.Sprintf("Could not confirm configuration: %v", confirmErr))
			return m, nil
		}
		if target := strings.TrimSpace(p.Name); target != "" && target != "draft" {
			m.draftProfileName = target
			m.matchedProfileName = target
		}

		if confirmErr != nil {
			toastCmd = m.notifyUser(fmt.Sprintf("Post-apply failed for %q: %v", p.Name, confirmErr), true)
		}

		m.mode = modeMain
		m.pending = nil
		m.disarmPendingRevert()
		m.disarmPendingRemote()
		m.markClean()
		m.setStatusOK("Configuration kept")
		if m.quitAfterApply {
			m.quitAfterApply = false
			return m, tea.Quit
		}
		return m, tea.Batch(m.refreshCmd(false), toastCmd)
	case "n", "esc":
		return m, m.revertCmd(*m.pending, "user request")
	default:
		return m, nil
	}
}

// View draws the screen in the alternate buffer and reports clicks, wheel
// turns and drags.
func (m Model) View() tea.View {
	view := tea.NewView(m.render())
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	return view
}

func (m Model) render() string {
	switch m.mode {
	case modeSave:
		return m.renderModalScreen(m.renderSavePrompt())
	case modeSaveConfirm:
		return m.renderModalScreen(m.renderSaveConfirm())
	case modeDeleteConfirm:
		return m.renderModalScreen(m.renderModalFrame("Delete profile?", []string{
			m.styles.warning.Render(fmt.Sprintf("Delete %q?", m.deleteProfileName)),
			"Your live layout will not change.",
			"",
			// Cancel carries the focus: it is what Enter does.
			m.styles.focused.UnsetPadding().Render(deleteCancelLabel) + "  " + m.styles.warning.Render(deleteConfirmLabel),
			"",
			m.styles.help.Render("y deletes. Enter, Esc or n cancels."),
		}))
	case modeConfirm:
		return m.renderModalScreen(m.renderConfirm())
	case modeModePicker:
		return m.renderModalScreen(m.renderModePicker())
	case modeNumericInput:
		if m.inlineEntryActive(m.input.FieldIndex) {
			return m.renderMain()
		}
		return m.renderModalScreen(m.renderNumericInput())
	case modeProfileExecInput:
		return m.renderModalScreen(m.renderProfileExecInput())
	case modeProfileRenameInput:
		return m.renderModalScreen(m.renderProfileRename())
	case modeKeybindings:
		return m.renderModalScreen(m.renderKeybindings())
	default:
		return m.renderMain()
	}
}

func (m Model) renderMain() string {
	tabs := m.renderTabs()
	toast := m.renderToast()
	toastHeight := 0
	if toast != "" {
		toastHeight = lipgloss.Height(toast) + 1
	}

	footerText := m.renderFooterBar()
	bodyHeight := max(3, m.mainBodyHeight(tabs, "", footerText)-toastHeight)

	var body string
	switch m.tab {
	case tabLayout:
		body = m.renderLayoutView(bodyHeight)
	case tabProfiles:
		body = m.renderProfilesView(bodyHeight)
	case tabWorkspaces:
		body = m.renderWorkspaceView(bodyHeight)
	}
	body = lipgloss.NewStyle().Height(bodyHeight).MaxHeight(bodyHeight).Render(body)

	styledFooter := m.decorateFooterBar(footerText)
	content := strings.Join([]string{
		tabs,
		body,
	}, "\n")
	if toast != "" {
		content = strings.Join([]string{
			content,
			lipgloss.PlaceHorizontal(m.footerContentWidth(), lipgloss.Center, toast),
		}, "\n")
	}
	content = strings.Join([]string{
		content,
		styledFooter,
	}, "\n")
	app := m.styles.app
	return app.Width(max(1, m.terminalWidth()-app.GetHorizontalFrameSize())).
		Height(max(1, m.terminalHeight()-app.GetVerticalFrameSize())).
		MaxHeight(max(1, m.terminalHeight()-app.GetVerticalFrameSize())).
		Render(content)
}

func (m Model) renderTabs() string {
	labels := []string{"Layout", "Workspaces", "Profiles"}
	parts := make([]string, 0, len(labels)*2+1)
	lineStyle := withFG(lipgloss.NewStyle(), m.styles.palette.paneBorder)
	parts = append(parts, lineStyle.Render("─"))
	// Only the selected tab carries the accent color, numeral included, so the
	// current tab reads at a glance.
	for idx, label := range labels {
		number := fmt.Sprintf("%d", idx+1)
		if int(m.tab) == idx {
			// The current page is a filled pill, so it reads without color too.
			pill := withBG(lipgloss.NewStyle().Bold(true), m.styles.palette.tabPillBg)
			parts = append(parts, pill.Render(" ")+withFG(pill, m.styles.palette.tabActiveFg).Render(number)+pill.Render(" "+label+" "))
		} else {
			numStyle := withFG(lipgloss.NewStyle().Bold(true), m.styles.palette.tabInactiveFg)
			parts = append(parts, m.styles.tabInactive.Render(fmt.Sprintf(" %s %s ", numStyle.Render(number), label)))
		}
		parts = append(parts, lineStyle.Render("─"))
	}

	left := lipgloss.JoinHorizontal(lipgloss.Center, parts...)
	status := m.renderTopStatus()
	width := m.footerContentWidth()
	availableStatus := max(1, width-lipgloss.Width(left)-2)
	if lipgloss.Width(status) > availableStatus {
		status = m.renderCompactTopStatus()
	}
	if lipgloss.Width(status) > availableStatus {
		status = ansi.Truncate(status, availableStatus, "")
	}
	statusStart := width - lipgloss.Width(status) - 1
	gap := max(1, statusStart-lipgloss.Width(left))
	return left + lineStyle.Render(strings.Repeat("─", gap)) + status + lineStyle.Render("─")
}

func (m Model) renderLayoutView(height int) string {
	g := m.layoutGeometry(hitRect{w: m.footerContentWidth(), h: height})
	canvas := m.renderCanvasPane(g.stage.w, g.stage.h)
	left := canvas
	if g.hardware.h > 0 {
		left = lipgloss.JoinVertical(lipgloss.Left, canvas, m.renderHardwarePane(g.hardware.w, g.hardware.h))
	}
	inspector := m.renderInspectorPane(g.inspector.w, g.inspector.h, g.compact)
	if g.compact {
		return lipgloss.JoinVertical(lipgloss.Left, left, inspector)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, left, strings.Repeat(" ", paneGapWidth), inspector)
}

// layoutGeometry is the single source of truth for where the layout tab's
// panes sit, shared by rendering and pointer hit-testing. The stage and the
// hardware facts for the pictured display share one column, as in the panel;
// the Display and Color controls own the other. Stacked on small terminals,
// the stage takes only the rows the arrangement needs.
type layoutPanes struct {
	stage, hardware, inspector hitRect
	compact                    bool
}

func (m Model) layoutGeometry(body hitRect) layoutPanes {
	if m.useCompactLayout(body.h) {
		hardware := m.hardwarePaneHeight(body.w)
		frame := m.styles.inactivePane.GetVerticalFrameSize()
		const inspectorMin = 6
		stage := clampInt(m.stageFitRows(body.w)+frame, 5, max(5, body.h-hardware-inspectorMin))
		if body.h-stage-hardware < 3 {
			// Too short for everything: keep a small stage and the controls,
			// and let the hardware box give up rows first.
			stage = clampInt(body.h/3, 3, stage)
			hardware = clampInt(body.h-stage-3, 0, hardware)
		}
		inspector := max(1, body.h-stage-hardware)
		return layoutPanes{
			stage:     hitRect{x: body.x, y: body.y, w: body.w, h: stage},
			hardware:  hitRect{x: body.x, y: body.y + stage, w: body.w, h: hardware},
			inspector: hitRect{x: body.x, y: body.y + stage + hardware, w: body.w, h: inspector},
			compact:   true,
		}
	}

	canvasWidth, inspectorWidth := m.layoutPaneWidths()
	hardware := min(m.hardwarePaneHeight(canvasWidth), max(0, body.h-8))
	return layoutPanes{
		stage:     hitRect{x: body.x, y: body.y, w: canvasWidth, h: body.h - hardware},
		hardware:  hitRect{x: body.x, y: body.y + body.h - hardware, w: canvasWidth, h: hardware},
		inspector: hitRect{x: body.x + canvasWidth + paneGapWidth, y: body.y, w: inspectorWidth, h: body.h},
	}
}

// stageFitRows is how many canvas rows the arrangement needs at this pane
// width: the width-limited scale, the stage margin, and the rows for displays
// drawn outside the geometry.
func (m Model) stageFitRows(paneWidth int) int {
	inner := max(1, paneWidth-m.styles.inactivePane.GetHorizontalFrameSize())
	rows := len(m.hiddenDisplayRows(max(1, inner-4), 99))
	return stageRowsFor(m.editOutputs, inner) + rows
}

// stageRowsFor mirrors canvasLayoutFor: the height at which the arrangement's
// width, not its height, limits the scale.
func stageRowsFor(outputs []editableOutput, width int) int {
	const cellW = 2.2
	canvasW := max(20, width-2)
	minX, minY, maxX, maxY, ok := 0, 0, 0, 0, false
	for _, output := range outputs {
		if !output.spatial() {
			continue
		}
		w, h := output.logicalSize()
		if !ok {
			minX, minY, maxX, maxY, ok = output.X, output.Y, output.X+w, output.Y+h, true
			continue
		}
		minX, minY = min(minX, output.X), min(minY, output.Y)
		maxX, maxY = max(maxX, output.X+w), max(maxY, output.Y+h)
	}
	if !ok {
		return 3
	}
	scale := float64(canvasW-4) / (float64(max(1, maxX-minX)) * cellW)
	return int(math.Ceil(float64(max(1, maxY-minY))*scale)) + 4
}

func (m Model) renderCanvasPane(width int, height int) string {
	tone := paneToneIdle
	if m.layoutFocus == layoutFocusCanvas && m.tab == tabLayout {
		tone = paneToneFocused
	}
	panel := m.paneStyle(tone)
	innerWidth := max(1, width-panel.GetHorizontalFrameSize())
	innerHeight := max(1, height-panel.GetVerticalFrameSize())
	body := padBlock(m.renderCanvas(innerWidth, innerHeight), innerWidth, innerHeight)
	return m.renderTitledPaneWithMeta(tone, "Monitor Layout", m.canvasPaneMeta(), body, width)
}

func (m Model) canvasPaneMeta() string {
	switch m.lidState {
	case lid.Open:
		return "Lid: open"
	case lid.Closed:
		return "Lid: closed"
	default:
		return ""
	}
}

func (m Model) renderCanvas(width, height int) string {
	if len(m.editOutputs) == 0 {
		return "(no monitors)"
	}
	if height <= 2 {
		selected := m.editOutputs[m.selectedOutput]
		lines := []string{fitString(selected.Name, width)}
		if height == 2 {
			lines = append(lines, fitString(selected.DisplayMode(), width))
		}
		return strings.Join(lines, "\n")
	}

	layout := m.canvasLayout(width, height)
	if !layout.ok && len(m.hiddenDisplayRows(width, height)) == 0 {
		if m.hasMirroredOutputs() {
			return "(mirrors shown below)"
		}
		return "(all monitors disabled)"
	}

	canvasW := layout.width
	canvasH := layout.height

	grid := m.newCanvasCells(canvasW, canvasH)
	draft := m.currentProfile("draft")
	workspaces := workspacePlanByConnector(slotLabeledRules(draft.Workspaces, profile.ResolveWorkspaceRules(draft, nil)))

	rects := append([]canvasRect(nil), layout.rects...)
	sort.SliceStable(rects, func(i, j int) bool {
		if rects[i].index == m.selectedOutput {
			return false
		}
		if rects[j].index == m.selectedOutput {
			return true
		}
		return rects[i].index < rects[j].index
	})

	for _, rect := range rects {
		output := m.editOutputs[rect.index]
		selected := rect.index == m.selectedOutput
		issue, _ := m.canvasOutputIssue(output)
		colors := m.canvasCardStyle(output, selected)
		paintCard(grid, rect, selected, colors, func(maxLines, maxWidth int) []cardLine {
			return m.monitorCardLines(output, workspaces[output.Name], monitorCardLayout,
				maxLines, maxWidth, colors, issue, m.styles.palette.warning)
		})
	}
	if m.snap != nil {
		for _, mark := range m.snap.Marks {
			for _, rect := range layout.rects {
				if rect.index == mark.OutputIndex {
					paintSnapMark(grid, rect, mark.Edge, m.styles.palette.snapHighlight)
				}
			}
		}
	}
	m.paintHiddenDisplays(grid)
	return renderCanvasCells(grid)
}

// inspectorLayout is the single source of truth shared by renderInspectorPane
// and inspectorFieldAt so their row math cannot drift.
type inspectorLayout struct {
	lines     []string
	fieldRows map[int]int // field index → index into lines
	// fieldLines is how many lines a field takes; only a wrapped Scale row
	// takes more than one.
	fieldLines map[int]int
	// choices holds each choice row's option spans, in columns from the
	// start of its line, for pointer selection.
	choices map[int][]choiceSpan
}

func (m Model) buildInspectorLayout(output editableOutput, innerWidth int, compact bool) inspectorLayout {
	lines := make([]string, 0, len(layoutFields)+2)

	labelWidth := 0
	shortLabels := compact || innerWidth < 34 || (m.inspectorTab == inspectorTabColor && innerWidth < 50)
	for _, field := range inspectorFieldsForTab(m.inspectorTab) {
		label := layoutFields[field]
		if shortLabels {
			label = layoutFieldShortLabel(field)
		}
		labelWidth = max(labelWidth, lipgloss.Width(label))
	}

	fieldRows := make(map[int]int, len(layoutFields))
	fieldLines := make(map[int]int, len(layoutFields))
	choices := make(map[int][]choiceSpan)
	for _, idx := range inspectorFieldsForTab(m.inspectorTab) {
		if idx == advancedFieldStart {
			lines = append(lines, "")
		}
		labelText := layoutFields[idx]
		if shortLabels {
			labelText = layoutFieldShortLabel(idx)
		}
		label := m.styles.label.Render(fmt.Sprintf("%-*s", labelWidth, labelText))
		focused := m.layoutFocus == layoutFocusInspector && idx == m.inspectorField && m.tab == tabLayout
		raw := m.layoutFieldValue(output, idx)
		issue, hasIssue := m.layoutFieldIssue(output, idx)
		fieldRows[idx] = len(lines)
		fieldLines[idx] = 1

		if idx == 2 || idx == fieldRefresh || (idx == 5 && !hasIssue) {
			var rows []string
			var spans []choiceSpan
			if idx == 2 {
				rows, spans = m.renderScaleRow(output, innerWidth-labelWidth-1, focused, !compact)
			} else if idx == 5 {
				rows, spans = m.renderVRRRow(raw, innerWidth-labelWidth-1, focused, !compact)
			} else {
				rows, spans = m.renderRefreshRow(output, innerWidth-labelWidth-1, focused, !compact)
			}
			if len(rows) > 0 {
				for i := range spans {
					spans[i].start += labelWidth + 1
					spans[i].end += labelWidth + 1
				}
				choices[idx] = spans
				indent := strings.Repeat(" ", labelWidth+1)
				for i, row := range rows {
					if i == 0 {
						lines = append(lines, label+" "+row)
					} else {
						lines = append(lines, indent+row)
					}
				}
				fieldLines[idx] = len(rows)
				continue
			}
		}

		if !hasIssue {
			if row, spans, ok := m.renderChoiceRow(idx, raw, innerWidth-labelWidth-1, focused); ok {
				for i := range spans {
					spans[i].start += labelWidth + 1
					spans[i].end += labelWidth + 1
				}
				choices[idx] = spans
				lines = append(lines, label+" "+row)
				continue
			}
		}

		if m.inlineEntryActive(idx) {
			lines = append(lines, label+" "+m.renderInlineEntry(innerWidth-labelWidth-1))
			continue
		}

		valueText := fieldOptionLabel(idx, raw)
		if idx == 2 {
			valueText += "x"
		}
		valueStyle := m.styles.value
		if hasIssue {
			valueStyle = m.styles.warning
		}
		if focused {
			valueStyle = m.styles.focused
			if hasIssue {
				valueStyle = withFG(valueStyle, m.styles.palette.warning)
			}
		}
		value := valueStyle.Render(valueText)
		if hasIssue {
			value = lipgloss.JoinHorizontal(lipgloss.Left, value, " ", m.styles.warning.Render("⚠ "+issue))
		}
		lines = append(lines, fmt.Sprintf("%s %s", label, value))
	}

	return inspectorLayout{lines: lines, fieldRows: fieldRows, fieldLines: fieldLines, choices: choices}
}

func inspectorFieldsForTab(tab inspectorTab) []int {
	if tab == inspectorTabColor {
		return []int{3, 4, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	}
	return []int{0, 1, fieldRefresh, 2, 5, 6, 7, 8, 9}
}

func (m *Model) normalizeInspectorField() {
	fields := inspectorFieldsForTab(m.inspectorTab)
	for _, field := range fields {
		if m.inspectorField == field {
			return
		}
	}
	if len(fields) > 0 {
		m.inspectorField = fields[0]
	}
}

func (m *Model) moveInspectorField(delta int) {
	fields := inspectorFieldsForTab(m.inspectorTab)
	if len(fields) == 0 {
		return
	}
	position := 0
	for idx, field := range fields {
		if field == m.inspectorField {
			position = idx
			break
		}
	}
	m.inspectorField = fields[clampIndex(position+delta, len(fields))]
}

// cycleLayoutPane walks the layout tab's three panes in the order they appear:
// the canvas, then Display, then Color. Tab moving between panes and the
// bracket keys always cycling monitors keeps each key to one meaning.
func (m *Model) cycleLayoutPane(delta int) {
	position := 0
	if m.layoutFocus == layoutFocusInspector {
		position = 1 + int(m.inspectorTab)
	}

	position = wrapIndex(position+delta, 3)
	if position == 0 {
		m.layoutFocus = layoutFocusCanvas
		return
	}
	m.layoutFocus = layoutFocusInspector
	m.inspectorTab = inspectorTab(position - 1)
	m.normalizeInspectorField()
}

func (m *Model) cycleInspectorTab(delta int) {
	m.inspectorTab = inspectorTab(wrapIndex(int(m.inspectorTab)+delta, 2))
	m.normalizeInspectorField()
}

func inspectorScrollOffset(totalLines, selectedLine, height int) int {
	if height <= 0 || selectedLine < height {
		return 0
	}
	offset := selectedLine - height + 1
	if offset < 0 {
		offset = 0
	}
	if offset >= totalLines {
		offset = totalLines - 1
	}
	return offset
}

func (m Model) renderInspectorPane(width int, height int, compact bool) string {
	tone := paneToneIdle
	if m.layoutFocus == layoutFocusInspector && m.tab == tabLayout {
		tone = paneToneFocused
	}
	panel := m.paneStyle(tone)
	innerWidth := max(1, width-panel.GetHorizontalFrameSize())
	innerHeight := max(1, height-panel.GetVerticalFrameSize())

	if len(m.editOutputs) == 0 {
		body := fitBlock("(none)", innerWidth, innerHeight)
		return m.renderInspectorTabbedPane(tone, body, width)
	}

	layout := m.buildInspectorLayout(m.editOutputs[m.selectedOutput], innerWidth, compact)
	lines := layout.lines

	if m.layoutFocus == layoutFocusInspector && m.tab == tabLayout {
		if row, ok := layout.fieldRows[m.inspectorField]; ok {
			// Keep every line of a wrapped field in view.
			row += max(1, layout.fieldLines[m.inspectorField]) - 1
			offset := inspectorScrollOffset(len(lines), row, innerHeight)
			lines = lines[offset:]
		}
	}

	body := fitBlock(strings.Join(lines, "\n"), innerWidth, innerHeight)
	return m.renderInspectorTabbedPane(tone, body, width)
}

// hardwarePaneHeight fits the six hardware facts: two columns of three rows
// when the pane is wide enough, one column of six otherwise.
func (m Model) hardwarePaneHeight(width int) int {
	inner := max(1, width-m.styles.staticPane.GetHorizontalFrameSize())
	return len(m.hardwareGridLines(inner)) + m.styles.staticPane.GetVerticalFrameSize()
}

func (m Model) renderHardwarePane(width, height int) string {
	panel := m.paneStyle(paneToneStatic)
	innerWidth := max(1, width-panel.GetHorizontalFrameSize())
	innerHeight := max(1, height-panel.GetVerticalFrameSize())
	body := fitBlock(strings.Join(m.hardwareGridLines(innerWidth), "\n"), innerWidth, innerHeight)
	return m.renderTitledPane(paneToneStatic, "Hardware", body, width)
}

// hardwareGridLines lays the selected display's hardware facts out in two
// columns when they fit, so the stage keeps the rows.
func (m Model) hardwareGridLines(width int) []string {
	if len(m.editOutputs) == 0 {
		return []string{m.styles.subtle.Render("(none)")}
	}
	rows := m.hardwareDetailRows(m.editOutputs[m.selectedOutput])
	labelWidth := 0
	valueWidth := 0
	for _, row := range rows {
		labelWidth = max(labelWidth, lipgloss.Width(row.label))
		valueWidth = max(valueWidth, lipgloss.Width(row.value))
	}
	columnWidth := labelWidth + 1 + valueWidth
	if width < columnWidth*2+4 {
		return m.renderDetailRows(rows)
	}
	half := (len(rows) + 1) / 2
	lines := make([]string, 0, half)
	column := max(columnWidth+4, width/2)
	for idx := 0; idx < half; idx++ {
		cell := func(row detailRow) string {
			return m.styles.label.Render(fmt.Sprintf("%-*s", labelWidth, row.label)) + " " + m.styles.value.Render(row.value)
		}
		line := cell(rows[idx])
		if idx+half < len(rows) {
			line += strings.Repeat(" ", max(1, column-lipgloss.Width(line))) + cell(rows[idx+half])
		}
		lines = append(lines, line)
	}
	return lines
}

func (m Model) renderInspectorTabbedPane(tone paneTone, body string, width int) string {
	title, titleWidth := m.renderInspectorTabs()
	return m.renderPaneWithTitle(tone, title, titleWidth, "", body, width)
}

// paneTone is how loud a pane's chrome should be. Only the pane your keys act
// on takes the accent; a pane that never takes focus still reads clearly; a
// pane you could switch to but have not stays muted.
type paneTone int

const (
	paneToneIdle paneTone = iota
	paneToneFocused
	paneToneStatic
)

func (m Model) paneStyle(tone paneTone) lipgloss.Style {
	switch tone {
	case paneToneFocused:
		return m.styles.activePane
	case paneToneStatic:
		return m.styles.staticPane
	default:
		return m.styles.inactivePane
	}
}

func (m Model) paneBorderColor(tone paneTone) string {
	switch tone {
	case paneToneFocused:
		return m.styles.palette.paneActiveBorder
	case paneToneStatic:
		return m.styles.palette.paneStaticBorder
	default:
		return m.styles.palette.paneBorder
	}
}

// renderTitledPane places the pane label inside its top border, leaving every
// interior row available to the editor. This mirrors the compact pane chrome
// used by terminal applications such as Lazygit.
func (m Model) renderTitledPane(tone paneTone, title, body string, width int) string {
	return m.renderTitledPaneWithMeta(tone, title, "", body, width)
}

func (m Model) renderTitledPaneWithMeta(tone paneTone, title, meta, body string, width int) string {
	styledTitle := withFG(lipgloss.NewStyle().Bold(true), m.paneBorderColor(tone)).Render(title)
	return m.renderPaneWithTitle(tone, styledTitle, lipgloss.Width(title), meta, body, width)
}

func (m Model) renderPaneWithTitle(tone paneTone, styledTitle string, titleWidth int, meta, body string, width int) string {
	panel := m.paneStyle(tone)
	rendered := panel.Width(styleRenderWidth(width, panel)).Render(body)
	lines := strings.Split(rendered, "\n")
	if len(lines) == 0 {
		return rendered
	}

	labelWidth := titleWidth + 2
	topWidth := lipgloss.Width(lines[0])
	start := 2
	if topWidth <= start+labelWidth+1 {
		return rendered
	}

	styledLabel := " " + styledTitle + " "
	lines[0] = ansi.Cut(lines[0], 0, start) + styledLabel + ansi.Cut(lines[0], start+labelWidth, topWidth)

	if meta != "" && len(lines) > 1 {
		bottom := len(lines) - 1
		bottomWidth := lipgloss.Width(lines[bottom])
		metaLabel := " " + meta + " "
		metaWidth := lipgloss.Width(metaLabel)
		metaStart := bottomWidth - metaWidth - 1
		if metaStart > 1 {
			styledMeta := withFG(lipgloss.NewStyle(), m.paneBorderColor(tone)).Render(metaLabel)
			lines[bottom] = ansi.Cut(lines[bottom], 0, metaStart) + styledMeta + ansi.Cut(lines[bottom], metaStart+metaWidth, bottomWidth)
		}
	}
	return strings.Join(lines, "\n")
}

func scrollLinesToFit(lines []string, selectedLine, height int) []string {
	offset := inspectorScrollOffset(len(lines), selectedLine, height)
	return lines[offset:]
}

func (m Model) renderProfilesView(height int) string {
	summaries := m.profileMatchSummaries()
	automaticWidth := m.profileAutomaticRect().w
	automatic := m.renderTitledPane(paneToneStatic, "Automatic profile selection", m.profileAutomaticRow(max(1, automaticWidth-m.styles.inactivePane.GetHorizontalFrameSize())), automaticWidth)

	if m.terminalWidth() < 96 {
		height -= profileAutomaticPaneHeight
		// Compact: stack vertically, list gets enough for profiles, details gets the rest.
		width := m.terminalWidth() - m.styles.app.GetHorizontalFrameSize()
		listHeight := m.compactProfileListHeight(height)
		left := m.renderProfileListPane(summaries, width, listHeight)
		right := m.renderProfileDetailPanes(summaries, width, max(3, height-listHeight))
		return lipgloss.JoinVertical(lipgloss.Left, automatic, left, right)
	}

	listWidth, detailWidth := m.sidePaneWidths(35)
	left := lipgloss.JoinVertical(lipgloss.Left, automatic, m.renderProfileListPane(summaries, listWidth, height-profileAutomaticPaneHeight))
	right := m.renderProfileDetailPanes(summaries, detailWidth, height)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, strings.Repeat(" ", paneGapWidth), right)
}

// profileActions fills the profile list's action rows, breaking the buttons in
// two where the pane is too narrow for one line.
func (m Model) profileActions(width int) string {
	if !m.renameAvailable() {
		return "\n" + fitString("[Preview] [Edit] [Delete]", width)
	}
	if line := "[Preview] [Edit] [Rename] [Delete]"; lipgloss.Width(line) <= width {
		return "\n" + line
	}
	return fitString("[Preview] [Edit]", width) + "\n" + fitString("[Rename] [Delete]", width)
}

func (m Model) compactProfileListHeight(height int) int {
	return clampInt(len(m.profiles)+profileListHeaderRows+profileListActionRows+2, 7, max(7, height/3))
}

func (m Model) renderProfileListPane(summaries []profileMatchSummary, width, height int) string {
	style := m.paneStyle(paneToneFocused)
	innerWidth := max(1, width-style.GetHorizontalFrameSize())
	innerHeight := max(1, height-style.GetVerticalFrameSize())
	cols := m.profileListColumns(innerWidth)
	rows := m.profileListRows(summaries, cols)
	actions := m.styles.value.Render(m.profileActions(innerWidth))
	if len(m.profiles) == 0 {
		actions = ""
	}
	lines := append([]string{m.profileListHeader(cols), ""}, rows[min(m.profileListScroll(innerHeight), len(rows)-1):]...)
	body := fitBlock(strings.Join(lines, "\n"), innerWidth, max(1, innerHeight-profileListActionRows)) + "\n" + actions
	return m.renderTitledPane(paneToneFocused, "Saved Profiles", body, width)
}

// profileCanvasMinHeight is the smallest pane that still shows a readable
// monitor card; below it the details pane keeps the text only.
const profileCanvasMinHeight = 8

func (m Model) renderProfileDetailPanes(summaries []profileMatchSummary, width, height int) string {
	style := m.paneStyle(paneToneStatic)
	innerWidth := max(1, width-style.GetHorizontalFrameSize())

	if len(m.profiles) == 0 {
		body := fitBlock(m.styles.subtle.Render("(no saved profiles)"), innerWidth, max(1, height-style.GetVerticalFrameSize()))
		return m.renderTitledPane(paneToneStatic, "Profile Details", body, width)
	}

	selected := m.profiles[m.selectedProfile]
	infoLines := m.renderDetailRows(m.profileDetailRows(selected, summaries[m.selectedProfile], innerWidth))
	stage, info := m.stageAndTextHeights(m.profileEditableOutputs(selected), width, height, len(infoLines))
	if stage == 0 {
		body := fitBlock(strings.Join(infoLines, "\n"), innerWidth, max(1, height-style.GetVerticalFrameSize()))
		return m.renderTitledPane(paneToneStatic, "Profile Details", body, width)
	}

	canvasInner := max(1, stage-style.GetVerticalFrameSize())
	canvas := fitBlock(m.renderProfileCanvas(selected, innerWidth, canvasInner), innerWidth, canvasInner)
	details := fitBlock(strings.Join(infoLines, "\n"), innerWidth, max(1, info-style.GetVerticalFrameSize()))
	return lipgloss.JoinVertical(lipgloss.Left,
		m.renderTitledPane(paneToneStatic, "Monitor Layout", canvas, width),
		m.renderTitledPane(paneToneStatic, "Profile Details", details, width),
	)
}

// stageAndTextHeights splits a preview column between a stage on top and
// the text below it. The text gets the rows it needs, up to half the column;
// the stage gets the rest and centres the arrangement in it. A column too
// short for a readable stage keeps only the text.
func (m Model) stageAndTextHeights(outputs []editableOutput, width, height, textLines int) (int, int) {
	frame := m.styles.staticPane.GetVerticalFrameSize()
	text := clampInt(textLines+frame, 1+frame, max(1+frame, height/2))
	if height-text < profileCanvasMinHeight {
		return 0, height
	}
	return height - text, text
}

func (m Model) renderWorkspaceView(height int) string {
	leftStyle := m.paneStyle(paneToneFocused)

	if m.terminalWidth() < 96 {
		// Compact: stack vertically, settings get enough room, preview gets the rest
		width := m.terminalWidth() - m.styles.app.GetHorizontalFrameSize()
		settingsHeight := clampInt(m.workspaceSettingsLineCount()+2, 6, (height*2)/3)
		innerW := max(1, width-leftStyle.GetHorizontalFrameSize())
		innerH := max(1, settingsHeight-leftStyle.GetVerticalFrameSize())
		settings := m.workspaceSettingsVisibleLines(innerH)
		leftBody := fitBlock(strings.Join(settings, "\n"), innerW, innerH)
		left := m.renderTitledPane(paneToneFocused, "Workspace Planner", leftBody, width)
		right := m.renderWorkspacePreviewPanes(width, max(3, height-settingsHeight))
		return lipgloss.JoinVertical(lipgloss.Left, left, right)
	}

	leftWidth, rightWidth := m.sidePaneWidths(35)
	innerH := max(1, height-leftStyle.GetVerticalFrameSize())
	settings := m.workspaceSettingsVisibleLines(innerH)
	leftBody := fitBlock(strings.Join(settings, "\n"), max(1, leftWidth-leftStyle.GetHorizontalFrameSize()), innerH)
	left := m.renderTitledPane(paneToneFocused, "Workspace Planner", leftBody, leftWidth)
	right := m.renderWorkspacePreviewPanes(rightWidth, height)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, strings.Repeat(" ", paneGapWidth), right)
}

// workspaceSettingsLines renders the planner form. Its row order is the one
// workspaceSettingsRect relies on for mouse hits, so keep them in step.
func (m Model) workspaceSettingsLines() []string {
	lines := make([]string, 0, m.workspaceSettingsLineCount())
	for line := 0; line < m.workspaceSettingsLineCount(); line++ {
		lines = append(lines, m.workspaceSettingsLine(line))
	}
	return lines
}

func (m Model) workspaceSettingsLine(line int) string {
	if line >= 0 && line < len(workspaceFields) {
		value := m.workspaceFieldValue(line)
		prefix := "  "
		if line == m.workspaceEdit.SelectedField {
			value = m.styles.focused.Render(value)
		} else {
			value = m.styles.value.Render(value)
		}
		return prefix + m.styles.label.Render(fmt.Sprintf("%-14s", workspaceFields[line])) + " " + value
	}
	if line == len(workspaceFields) {
		return ""
	}
	if line == len(workspaceFields)+1 {
		if m.workspaceEdit.Strategy == profile.WorkspaceStrategyManual {
			return m.styles.label.Render("Workspace → display") + "  " + m.styles.subtle.Render("←/→ assigns")
		}
		if m.perDisplayDelegated() {
			return m.styles.label.Render("Monitor order") + "  " + m.styles.subtle.Render("Omarchy numbers displays")
		}
		return m.styles.label.Render("Monitor order") + "  " + m.styles.subtle.Render("←/→ reorders")
	}

	item := line - len(workspaceFields) - 2
	if item < 0 || item >= m.workspaceListItemCount() {
		return m.styles.subtle.Render("  (none)")
	}
	if m.workspaceEdit.Strategy == profile.WorkspaceStrategyManual {
		rule := m.workspaceEdit.Rules[item]
		label := m.manualWorkspaceRuleOutputLabel(rule)
		prefix := "  "
		if len(workspaceFields)+item == m.workspaceEdit.SelectedField {
			label = m.styles.focused.Render(label)
		} else {
			label = m.styles.value.Render(label)
		}
		workspace := m.styles.subtle.Render(fmt.Sprintf("%-14s", "Workspace "+blankFallback(rule.Workspace, "?")))
		return prefix + workspace + " " + label
	}

	label := m.outputLabelForKey(m.workspaceEdit.MonitorOrder[item])
	prefix := "  "
	if len(workspaceFields)+item == m.workspaceEdit.SelectedField {
		prefix = m.styles.statusOK.Render("> ")
		label = m.styles.focused.Render(label)
	} else {
		label = m.styles.value.Render(label)
	}
	return fmt.Sprintf("%s%s %s", prefix, m.styles.subtle.Render(fmt.Sprintf("%d.", item+1)), label)
}

func (m Model) workspaceSelectedLine() int {
	if m.workspaceEdit.SelectedField < len(workspaceFields) {
		return m.workspaceEdit.SelectedField
	}
	return len(workspaceFields) + 2 + m.workspaceEdit.SelectedField - len(workspaceFields)
}

func (m Model) workspaceSettingsScrollOffset(height int) int {
	return inspectorScrollOffset(m.workspaceSettingsLineCount(), m.workspaceSelectedLine(), height)
}

func (m Model) workspaceSettingsVisibleLines(height int) []string {
	offset := m.workspaceSettingsScrollOffset(height)
	end := min(m.workspaceSettingsLineCount(), offset+max(1, height))
	lines := make([]string, 0, max(0, end-offset))
	for line := offset; line < end; line++ {
		lines = append(lines, m.workspaceSettingsLine(line))
	}
	return lines
}

// renderWorkspacePreviewPanes shows the resolved plan as an aligned list and,
// when there is room, the same plan laid over the monitor arrangement.
func (m Model) renderWorkspacePreviewPanes(width, height int) string {
	style := m.paneStyle(paneToneStatic)
	innerWidth := max(1, width-style.GetHorizontalFrameSize())

	settings := m.workspaceEdit.settings()
	outputs := m.currentProfileOutputs()
	var rules []profile.WorkspaceRule
	if settings.Enabled {
		rules = settings.Rules
		if settings.Strategy != profile.WorkspaceStrategyManual && settings.Strategy != "" {
			rules = m.workspacePlan(outputs, settings)
		}
		rules = slotLabeledRules(settings, rules)
	}

	planLines := make([]string, 0, len(outputs)+2)
	if !settings.Enabled {
		planLines = append(planLines, m.styles.subtle.Render("Off: hyprmoncfg writes no workspace rules."))
	} else if rows := m.workspacePlanRows(rules, outputs, innerWidth); len(rows) > 0 {
		planLines = append(planLines, rows...)
	} else {
		planLines = append(planLines, m.styles.subtle.Render("(no workspace rules configured)"))
	}

	stage, planHeight := m.stageAndTextHeights(m.editOutputs, width, height, len(planLines))
	if stage == 0 {
		body := fitBlock(strings.Join(planLines, "\n"), innerWidth, max(1, height-style.GetVerticalFrameSize()))
		return m.renderTitledPane(paneToneStatic, "Workspace Plan", body, width)
	}

	plan := fitBlock(strings.Join(planLines, "\n"), innerWidth, max(1, planHeight-style.GetVerticalFrameSize()))
	canvasInner := max(1, stage-style.GetVerticalFrameSize())
	canvas := fitBlock(m.renderWorkspaceCanvas(workspacePlanByConnector(rules), innerWidth, canvasInner), innerWidth, canvasInner)
	return lipgloss.JoinVertical(lipgloss.Left,
		m.renderTitledPane(paneToneStatic, "Monitor Layout", canvas, width),
		m.renderTitledPane(paneToneStatic, "Workspace Plan", plan, width),
	)
}

func (m Model) renderSavePrompt() string {
	if m.saveDialog == nil {
		return m.renderModalFrame("Save Profile", nil)
	}
	title := "Save Profile"
	body := make([]string, 0, 12)
	if m.saveDialog.Purpose == saveDialogQuit {
		title = "Save Before Quitting"
		body = append(body,
			m.styles.warning.Render("You have unsaved monitor changes."),
			m.styles.subtle.Render("Save and apply them before quitting."),
			"",
		)
	}
	inputBox := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(m.styles.palette.paneActiveBorder)).
		Padding(0, 1).
		Render(m.saveDialog.Input.View())
	body = append(body,
		m.styles.label.Render("Name"),
		inputBox,
		"",
		m.saveDialog.List.View(),
		"",
		m.styles.label.Render("Action"),
		m.renderSaveActionButtons(),
		"",
	)
	if status := m.renderErrorStatus(); status != "" {
		body = append(body, status, "")
	}
	// Wrap the help instead of cutting it off. Tall terminals keep the dialog
	// narrow; short ones spend width to save rows.
	helpWidth := max(20, m.modalMaxWidth()-6)
	if m.terminalHeight() >= 30 {
		helpWidth = min(helpWidth, 56)
	}
	body = append(body, m.styles.help.Width(helpWidth).Render("Type to filter names. Up/Down selects an existing profile. Left/Right or Tab switches action. Enter confirms. Esc cancels."))
	return m.renderModalFrame(title, body)
}

func (m Model) renderSaveConfirm() string {
	consequence := "The existing profile will be replaced with the current draft."
	if m.saveDialog != nil && m.saveDialog.Action == saveActionApply {
		consequence = "The existing profile will be replaced and then applied to the live layout."
	} else if m.saveDialog != nil && m.saveDialog.Action == saveActionSaveQuit {
		consequence = "The existing profile will be replaced, applied, then hyprmoncfg will quit."
	}

	body := []string{
		m.styles.warning.Render(fmt.Sprintf("Overwrite profile %q?", m.saveOverwrite)),
		m.styles.subtle.Render(consequence),
		"",
		m.styles.help.Render("Enter or y overwrites. Esc or n cancels."),
	}
	return m.renderModalFrame("Confirm Overwrite", body)
}

// renderConfirm is the Keep/Revert step of a preview. It says what is being
// kept, drains a meter toward the daemon's deadline, and keeps both actions
// visible as buttons at every terminal size. The deadline is authoritative;
// the meter only shows it.
func (m Model) renderConfirm() string {
	if m.pending == nil {
		return m.renderModalFrame("Keep this layout?", nil)
	}

	remaining := m.pending.deadline.Sub(m.clock())
	if remaining < 0 {
		remaining = 0
	}
	seconds := int(math.Ceil(remaining.Seconds()))
	total := m.pending.total
	if total < remaining || total <= 0 {
		total = apply.DefaultPreviewTimeout
		if remaining > total {
			total = remaining
		}
	}

	title := "Keep this layout?"
	subject := "Your changes"
	if name := strings.TrimSpace(m.pending.profile.Name); name != "" && name != "draft" {
		title = "Keep this profile?"
		subject = name
	}

	width := clampInt(m.modalMaxWidth()-6, 20, 58)
	unit := "seconds"
	if seconds == 1 {
		unit = "second"
	}
	// Short terminals drop the spacing rows and the modal padding, so Keep
	// and Revert stay on screen below the editor's normal minimum size.
	compact := m.terminalHeight() < 20
	gap := func() []string {
		if compact {
			return nil
		}
		return []string{""}
	}
	body := []string{m.styles.value.Render(fitString(subject+" · the previous layout returns in "+strconv.Itoa(seconds)+" "+unit, width))}
	body = append(body, gap()...)
	body = append(body, m.renderCountdownMeter(remaining, total, width))

	if stage := m.confirmStageRows(width); stage > 0 {
		outputs := m.profileEditableOutputs(m.pending.profile)
		canvas := m.renderStaticCanvas(outputs, width, stage, func(output editableOutput) canvasCard {
			colors := m.staticCardStyle()
			return canvasCard{colors: colors, body: func(maxLines, maxWidth int) []cardLine {
				return m.monitorCardLines(output, nil, monitorCardProfile, maxLines, maxWidth, colors, "", m.styles.palette.warning)
			}}
		})
		body = append(body, "", fitBlock(canvas, width, stage))
	}

	body = append(body, gap()...)
	body = append(body, m.renderConfirmButtons(width))
	if status := m.renderErrorStatus(); status != "" {
		body = append(body, status)
	}
	body = append(body, gap()...)
	help := m.confirmApplyHelp()
	for _, output := range m.pending.profile.Outputs {
		if output.Enabled && output.RotationAuto && output.MirrorOf == "" {
			help += "\nAuto rotation resumes after Keep."
			break
		}
	}
	body = append(body, m.styles.help.Width(width).Render(help))
	if compact {
		lines := append([]string{m.styles.modalTitle.Render(title)}, body...)
		return m.styles.modal.Padding(0, 1).MaxWidth(m.modalMaxWidth()).Render(strings.Join(lines, "\n"))
	}
	return m.renderModalFrame(title, body)
}

// confirmStageRows sizes the miniature of the layout being kept, which only
// appears when the terminal has rows to spare for it.
func (m Model) confirmStageRows(width int) int {
	spare := m.terminalHeight() - 21
	if spare < 6 || m.pending == nil {
		return 0
	}
	return clampInt(stageRowsFor(m.profileEditableOutputs(m.pending.profile), width), 5, min(12, spare))
}

// renderCountdownMeter drains from left to right as the deadline nears and
// ends with the seconds left, so the countdown does not rely on color.
func (m Model) renderCountdownMeter(remaining, total time.Duration, width int) string {
	seconds := int(math.Ceil(remaining.Seconds()))
	label := fmt.Sprintf(" %2ds", seconds)
	bar := max(4, width-lipgloss.Width(label))
	filled := 0
	if total > 0 {
		filled = int(math.Round(float64(bar) * float64(remaining) / float64(total)))
	}
	filled = clampInt(filled, 0, bar)
	fill := m.styles.statusOK
	if seconds <= 5 {
		fill = m.styles.warning
	}
	return fill.Render(strings.Repeat("━", filled)) +
		withFG(lipgloss.NewStyle(), m.styles.palette.meterEmpty).Render(strings.Repeat("─", bar-filled)) +
		fill.Render(label)
}

const (
	confirmKeepLabel   = "[Keep]"
	confirmRevertLabel = "[Revert]"
)

func (m Model) renderConfirmButtons(width int) string {
	buttons := m.styles.value.Render(confirmRevertLabel) + "  " + m.styles.focused.UnsetPadding().Render(confirmKeepLabel)
	return lipgloss.PlaceHorizontal(width, lipgloss.Right, buttons)
}

// answerKey normalizes a yes/no keypress. A prompt like "Press y" is answered
// with Shift held often enough that a case-sensitive match reads as the dialog
// being broken.
func answerKey(msg tea.KeyPressMsg) string {
	key := msg.String()
	if len([]rune(key)) == 1 {
		return strings.ToLower(key)
	}
	return key
}

func (m Model) confirmApplyHelp() string {
	if m.quitAfterApply {
		return "Enter or y keeps it and quits. Esc or n reverts."
	}
	return "Enter or y keeps it. Esc or n reverts."
}

func (m Model) renderToast() string {
	if m.toast == nil || strings.TrimSpace(m.toast.message) == "" {
		return ""
	}
	style := m.styles.toast
	if m.toast.err {
		style = m.styles.toastError
	}
	return style.MaxWidth(max(24, m.terminalWidth()-8)).Render(m.toast.message)
}

func (m Model) renderStatus() string {
	if m.status == "" {
		return ""
	}
	if m.statusErr {
		return m.styles.statusError.MaxWidth(max(20, m.terminalWidth()-2)).Render(m.status)
	}
	return m.styles.statusOK.MaxWidth(max(20, m.terminalWidth()-2)).Render(m.status)
}

func (m Model) renderErrorStatus() string {
	if m.status == "" || !m.statusErr {
		return ""
	}
	return m.styles.statusError.MaxWidth(max(20, m.modalMaxWidth()-6)).Render(m.status)
}

func (m Model) mainBodyHeight(tabs string, status string, help string) int {
	reserved := lipgloss.Height(tabs) + lipgloss.Height(help)
	return max(3, m.terminalHeight()-reserved)
}

func (m Model) useCompactLayout(bodyHeight int) bool {
	return bodyHeight < 14 || m.terminalWidth() < 96
}

func (m Model) inspectorDetailLines(output editableOutput) []string {
	return m.hardwareDetailLines(output)
}

func outputTypeLabel(output editableOutput) string {
	if output.IsInternal {
		return "Internal display"
	}
	return "External display"
}

func fitBlock(text string, width int, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	wrapper := lipgloss.NewStyle().Width(width).MaxWidth(width)
	raw := strings.Split(text, "\n")
	lines := make([]string, 0, height)
	for _, line := range raw {
		rendered := wrapper.Render(line)
		lines = append(lines, strings.Split(rendered, "\n")...)
		if len(lines) >= height {
			break
		}
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

// padBlock sizes a block whose lines never need wrapping, such as the canvas
// grid: it pads or cuts each line and the line count. It is the cheap
// counterpart of fitBlock, which re-wraps every line, and it runs on every
// frame of a drag.
func padBlock(text string, width int, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := strings.Split(text, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for idx, line := range lines {
		w := ansi.StringWidth(line)
		switch {
		case w > width:
			lines[idx] = ansi.Truncate(line, width, "")
		case w < width:
			lines[idx] = line + strings.Repeat(" ", width-w)
		}
	}
	return strings.Join(lines, "\n")
}

// Lip Gloss v2 Width includes padding and borders, but adds margins outside
// it. Convert the total pane width allocated by the layout into the value
// Width expects while leaving the pane's internal padding intact.
func styleRenderWidth(total int, style lipgloss.Style) int {
	return max(1, total-style.GetHorizontalMargins())
}

func (m *Model) loadLiveState() {
	prevOutputs := m.editOutputs
	selectedKey := ""
	if m.selectedOutput >= 0 && m.selectedOutput < len(prevOutputs) {
		selectedKey = prevOutputs[m.selectedOutput].Key
	}
	draft, sourceName, suggestedName := profile.EditorProfileFromOrientedState(m.profiles, m.monitors, m.workspaceRules, m.rotationQuarters())
	if len(prevOutputs) > 0 && !m.resetRequested {
		previous := profile.Profile{Outputs: make([]profile.OutputConfig, 0, len(prevOutputs))}
		for _, output := range prevOutputs {
			previous.Outputs = append(previous.Outputs, output.profileOutput())
		}
		profile.PreserveUnreportedSettings(&draft, previous)
	}

	m.editOutputs = make([]editableOutput, 0, len(draft.Outputs))
	for _, saved := range draft.Outputs {
		live, ok := m.findLiveMonitor(saved)
		m.editOutputs = append(m.editOutputs, editableOutputFromProfile(saved, live, ok))
	}
	m.recoverMirroredIdentity()
	m.workspaceEdit = workspaceEditorFromSettings(draft.Workspaces, m.editOutputs)
	m.disableUnknownOutputs = draft.DisableUnknownOutputs
	m.matchedProfileName = ""
	m.activeProfileName = ""
	if sourceName != "" {
		m.draftProfileName = sourceName
		m.matchedProfileName = sourceName
		m.activeProfileName = sourceName
		m.draftExec = draft.Exec
	} else {
		m.draftProfileName = ""
		m.draftExec = ""
		m.matchedProfileName = suggestedName
	}
	m.resetRequested = false
	if idx := focusedOutputIndex(m.editOutputs); idx >= 0 {
		m.selectedOutput = idx
	} else if selectedKey != "" {
		m.selectedOutput = outputIndexByKey(m.editOutputs, selectedKey)
	}
	m.selectedOutput = clampIndex(m.selectedOutput, len(m.editOutputs))
	m.inspectorField = clampIndex(m.inspectorField, len(layoutFields))
	// matchedProfileName is already "the active profile, or the best scoring
	// one", which is the profile worth landing on in the profiles tab.
	if idx := m.profileIndexByName(m.matchedProfileName); idx >= 0 {
		m.selectedProfile = idx
	}
	m.picker = nil
	m.input = nil
	m.drag = nil
	m.markClean()

	m.revalidate()
}

func (m *Model) loadProfile(p profile.Profile) {
	outputs := make([]editableOutput, 0, len(p.Outputs))
	for _, saved := range p.Outputs {
		live, ok := m.findLiveMonitor(saved)
		outputs = append(outputs, editableOutputFromProfile(saved, live, ok))
	}
	m.editOutputs = outputs
	m.workspaceEdit = workspaceEditorFromSettings(p.Workspaces, m.editOutputs)
	m.disableUnknownOutputs = p.DisableUnknownOutputs
	m.selectedOutput = clampIndex(0, len(m.editOutputs))
	m.inspectorField = 0
	m.picker = nil
	m.input = nil
	m.drag = nil
	m.dirty = true
	m.draftSaved = true
	m.draftProfileName = p.Name
	m.matchedProfileName = p.Name
	m.draftExec = p.Exec
	m.setStatusOK(fmt.Sprintf("Loaded profile %q into editor", p.Name))

	m.revalidate()
}

// recoverMirroredIdentity restores Make/Model/Serial/Key for monitors whose
// identity was degraded by Hyprland while mirroring. It looks up the real
// identity from saved profiles by matching connector names.
func (m *Model) recoverMirroredIdentity() {
	for i, output := range m.editOutputs {
		if output.MirrorOf == "" || strings.TrimSpace(output.Make+" "+output.Model) != "" {
			continue
		}
		for _, prof := range m.profiles {
			for _, saved := range prof.Outputs {
				if saved.Name == output.Name && strings.TrimSpace(saved.Make+" "+saved.Model) != "" {
					m.editOutputs[i].Make = saved.Make
					m.editOutputs[i].Model = saved.Model
					m.editOutputs[i].Serial = saved.Serial
					m.editOutputs[i].Key = saved.Key
					break
				}
			}
			if strings.TrimSpace(m.editOutputs[i].Make+" "+m.editOutputs[i].Model) != "" {
				break
			}
		}
	}
}

func (m *Model) syncSelections() {
	m.selectedOutput = clampIndex(m.selectedOutput, len(m.editOutputs))
	m.selectedProfile = clampIndex(m.selectedProfile, len(m.profiles))
	m.inspectorField = clampIndex(m.inspectorField, len(layoutFields))
	workspaceItems := m.workspaceItemCount()
	m.workspaceEdit.SelectedField = clampIndex(m.workspaceEdit.SelectedField, workspaceItems)
	if m.workspaceEdit.SelectedField >= len(workspaceFields) {
		m.workspaceEdit.SelectedOrder = m.workspaceEdit.SelectedField - len(workspaceFields)
	} else {
		m.workspaceEdit.SelectedOrder = clampIndex(m.workspaceEdit.SelectedOrder, len(m.workspaceEdit.MonitorOrder))
	}
}

func (m Model) profileExists(name string) bool {
	_, ok := m.profileByName(name)
	return ok
}

func (m Model) profileIndexByName(name string) int {
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return -1
	}
	for idx, prof := range m.profiles {
		if strings.TrimSpace(strings.ToLower(prof.Name)) == name {
			return idx
		}
	}
	return -1
}

func (m Model) profileByName(name string) (profile.Profile, bool) {
	name = strings.TrimSpace(strings.ToLower(name))
	for _, prof := range m.profiles {
		if strings.TrimSpace(strings.ToLower(prof.Name)) == name {
			return prof, true
		}
	}
	return profile.Profile{}, false
}

func (m Model) hasMirroredOutputs() bool {
	for _, output := range m.editOutputs {
		if output.Enabled && output.MirrorOf != "" {
			return true
		}
	}
	return false
}

func (m Model) mirrorSummaryLabels() []string {
	labels := make([]string, 0)
	for _, output := range m.editOutputs {
		if !output.Enabled || output.MirrorOf == "" {
			continue
		}
		labels = append(labels, fmt.Sprintf("%s -> %s", output.Name, m.outputNameForKey(output.MirrorOf)))
	}
	return labels
}

func (m Model) outputNameForKey(key string) string {
	return outputNameForKeyIn(m.editOutputs, key)
}

func outputNameForKeyIn(outputs []editableOutput, key string) string {
	for _, output := range outputs {
		if output.Key == key {
			return output.Name
		}
	}
	return key
}

// moveSelectedOutputToOrigin puts the selected monitor where Hyprland's own
// `position = auto` would put a first monitor, so the layout can be compared
// against what Hyprland does on its own.
func (m *Model) moveSelectedOutputToOrigin() {
	if len(m.editOutputs) == 0 || !m.canMoveSelectedOutput() {
		return
	}
	if m.editOutputs[m.selectedOutput].X == 0 && m.editOutputs[m.selectedOutput].Y == 0 {
		return
	}
	m.placeSelected(0, 0, 0)
}

// canMoveSelectedOutput reports whether moving the selection means anything. A
// mirroring display shows its source's image wherever Hyprland decides to put
// it, so accepting a move would only leave the draft permanently different from
// what any apply can produce.
func (m *Model) canMoveSelectedOutput() bool {
	output := m.editOutputs[m.selectedOutput]
	if output.MirrorOf == "" {
		return true
	}
	m.setStatusErr(fmt.Sprintf("%s mirrors %s and follows it; move %s instead",
		output.Name, m.outputNameForKey(output.MirrorOf), m.outputNameForKey(output.MirrorOf)))
	return false
}

// moveSelectedOutput nudges the selected display. Like the panel, a nudge
// into occupied space resolves to a clear edge.
func (m *Model) moveSelectedOutput(dx, dy int) {
	if len(m.editOutputs) == 0 || !m.canMoveSelectedOutput() {
		return
	}
	output := m.editOutputs[m.selectedOutput]
	m.placeSelected(output.X+dx, output.Y+dy, 0)
}

func (m *Model) toggleSelectedOutput() {
	if len(m.editOutputs) == 0 {
		return
	}
	m.guardLayoutEdit(func() {
		m.editOutputs[m.selectedOutput].Enabled = !m.editOutputs[m.selectedOutput].Enabled
	})
}

func (m Model) analyzeSelectedSnap(threshold int) snapAnalysis {
	shared := profile.AnalyzeSnap(m.currentProfileOutputs(), m.selectedOutput, threshold)
	convertMarks := func(marks []profile.SnapMark) []snapMark {
		converted := make([]snapMark, 0, len(marks))
		for _, mark := range marks {
			converted = append(converted, snapMark{OutputIndex: mark.OutputIndex, Edge: snapEdge(mark.Edge)})
		}
		return converted
	}
	return snapAnalysis{
		x: snapAxisCandidate{pos: shared.X.Pos, dist: shared.X.Dist, marks: convertMarks(shared.X.Marks)},
		y: snapAxisCandidate{pos: shared.Y.Pos, dist: shared.Y.Dist, marks: convertMarks(shared.Y.Marks)},
	}
}

func (m Model) previewSelectedSnap(threshold int) *snapHintState {
	analysis := m.analyzeSelectedSnap(threshold)
	var marks []snapMark
	if analysis.x.dist <= threshold {
		marks = append(marks, analysis.x.marks...)
	}
	if analysis.y.dist <= threshold {
		marks = append(marks, analysis.y.marks...)
	}
	if len(marks) == 0 {
		return nil
	}
	return &snapHintState{Marks: marks}
}

// snapSelectedOutput is Place beside: flush against the nearest display on
// one side, centred on the other axis, through the shared placement rules.
func (m *Model) snapSelectedOutput(direction snapDirection) tea.Cmd {
	if len(m.editOutputs) == 0 || m.selectedOutput < 0 || m.selectedOutput >= len(m.editOutputs) {
		return nil
	}

	selected := m.editOutputs[m.selectedOutput]
	if !selected.Enabled || selected.MirrorOf != "" {
		m.setStatusErr("Selected monitor must be enabled and not mirrored to snap")
		return nil
	}

	x, y, anchorIndex, ok := profile.BesidePosition(m.currentProfileOutputs(), m.selectedOutput, direction.place())
	if !ok {
		m.setStatusErr("No other enabled monitor available for snapping")
		return nil
	}
	if _, placed := m.placeSelected(x, y, 0); !placed {
		return nil
	}

	var marks []snapMark
	switch direction {
	case snapDirectionLeft:
		marks = []snapMark{{m.selectedOutput, snapEdgeRight}, {anchorIndex, snapEdgeLeft}}
	case snapDirectionRight:
		marks = []snapMark{{m.selectedOutput, snapEdgeLeft}, {anchorIndex, snapEdgeRight}}
	case snapDirectionUp:
		marks = []snapMark{{m.selectedOutput, snapEdgeBottom}, {anchorIndex, snapEdgeTop}}
	case snapDirectionDown:
		marks = []snapMark{{m.selectedOutput, snapEdgeTop}, {anchorIndex, snapEdgeBottom}}
	}
	m.setStatusOK(fmt.Sprintf("Snapped %s %s %s", selected.Name, direction.relation(), m.editOutputs[anchorIndex].Name))
	return m.showSnapHint(&snapHintState{Marks: marks})
}

func (m Model) nearestSnapOutput() int {
	return profile.NearestAnchor(m.currentProfileOutputs(), m.selectedOutput)
}

func (d snapDirection) place() profile.PlaceDirection {
	switch d {
	case snapDirectionLeft:
		return profile.PlaceLeft
	case snapDirectionRight:
		return profile.PlaceRight
	case snapDirectionUp:
		return profile.PlaceAbove
	default:
		return profile.PlaceBelow
	}
}

func (d snapDirection) relation() string {
	switch d {
	case snapDirectionLeft:
		return "left of"
	case snapDirectionRight:
		return "right of"
	case snapDirectionUp:
		return "above"
	case snapDirectionDown:
		return "below"
	default:
		return ""
	}
}

// reflowAfterResize keeps a layout packed when an output's logical size
// changes. Scale, mode, and transform all move an output's right and bottom
// edges while its top-left corner stays put, so without this the displays
// beside it gap or overlap. Displays attached to it past the old right or
// bottom edge move with that edge, so its row and column keep their spacing;
// profile.ReflowAfterResize defines which displays are attached.
func (m *Model) reflowAfterResize(index, oldWidth, oldHeight int) {
	outputs := m.currentProfileOutputs()
	profile.ReflowAfterResize(outputs, index, oldWidth, oldHeight)
	for idx := range outputs {
		m.editOutputs[idx].X = outputs[idx].X
		m.editOutputs[idx].Y = outputs[idx].Y
	}
}

func (m *Model) adjustInspectorField(delta int) {
	if len(m.editOutputs) == 0 {
		return
	}
	switch m.inspectorField {
	case 7, 8:
		if !m.canMoveSelectedOutput() {
			return
		}
		output := m.editOutputs[m.selectedOutput]
		if m.inspectorField == 7 {
			m.placeSelected(output.X+delta*10, output.Y, 0)
		} else {
			m.placeSelected(output.X, output.Y+delta*10, 0)
		}
		return
	}
	// Choice rows step like Omarchy's pill rows: arrows and h/l stop at the
	// first and last option; Enter advances and wraps.
	if values := inspectorChoiceValues(m.inspectorField); len(values) > 0 {
		current := m.layoutFieldValue(m.editOutputs[m.selectedOutput], m.inspectorField)
		pos := 0
		for idx, value := range values {
			if value == current {
				pos = idx
				break
			}
		}
		m.setInspectorChoice(m.inspectorField, values[clampInt(pos+delta, 0, len(values)-1)])
		return
	}
	m.guardLayoutEdit(func() { m.adjustInspectorFieldUnguarded(delta) })
}

func (m *Model) adjustInspectorFieldUnguarded(delta int) {
	output := &m.editOutputs[m.selectedOutput]
	oldWidth, oldHeight := output.logicalSize()
	switch m.inspectorField {
	case 0:
		output.Enabled = !output.Enabled
	case 1:
		output.stepResolution(delta)
	case fieldRefresh:
		output.stepRefresh(delta, false)
	case 2:
		output.Scale = nextSharpScale(output.Width, output.Height, output.Scale, delta)
	case 3:
		// Hyprland's bitdepth is a boolean in disguise: its parser only asks
		// whether the value is "10", so anything else means 10-bit off. There is
		// no 16-bit path to offer, and offering one would silently hand back 8.
		depths := []int{8, 10}
		current := 0
		for i, d := range depths {
			if d == output.Bitdepth {
				current = i
				break
			}
		}
		output.Bitdepth = depths[wrapIndex(current+delta, len(depths))]
	case 4:
		presets := []string{"srgb", "auto", "wide", "hdr", "hdredid", "dcip3", "dp3", "adobe", "edid"}
		current := 0
		for i, p := range presets {
			if p == output.CM {
				current = i
				break
			}
		}
		output.CM = presets[wrapIndex(current+delta, len(presets))]
	case 5:
		output.VRR = wrapValue(output.VRR+delta, -1, 3)
	case 6:
		output.Transform = wrapValue(output.Transform+delta, 0, 7)
	case 9:
		targets := []string{""}
		for i, other := range m.editOutputs {
			if i != m.selectedOutput {
				targets = append(targets, other.Key)
			}
		}
		current := 0
		for i, t := range targets {
			if t == output.MirrorOf {
				current = i
				break
			}
		}
		output.MirrorOf = targets[wrapIndex(current+delta, len(targets))]
	case 10:
		output.SDRBrightness = clampFloat(sdrMultiplier(output.SDRBrightness)+float64(delta)*0.05, 0, 3.0)
	case 11:
		output.SDRSaturation = clampFloat(sdrMultiplier(output.SDRSaturation)+float64(delta)*0.05, 0, 3.0)
	case 12:
		output.SDRMinLuminance = clampFloat(output.SDRMinLuminance+float64(delta)*0.005, 0, 1.0)
	case 13:
		output.SDRMaxLuminance = clampInt(output.SDRMaxLuminance+delta*10, 0, 1000)
	case 14:
		eotfs := []string{"default", "gamma22", "srgb"}
		cur := 0
		for i, e := range eotfs {
			if e == output.SDREOTF {
				cur = i
				break
			}
		}
		output.SDREOTF = eotfs[wrapIndex(cur+delta, len(eotfs))]
	case 15:
		output.MinLuminance = clampFloat(output.MinLuminance+float64(delta)*0.001, 0, 1000.0)
	case 16:
		output.MaxLuminance = clampInt(output.MaxLuminance+delta*10, 0, 2000)
	case 17:
		output.MaxAvgLuminance = clampInt(output.MaxAvgLuminance+delta*10, 0, 2000)
	case 18:
		vals := []int{-1, 0, 1}
		cur := 1
		for i, v := range vals {
			if v == output.SupportsWideColor {
				cur = i
				break
			}
		}
		output.SupportsWideColor = vals[wrapIndex(cur+delta, len(vals))]
	case 19:
		vals := []int{-1, 0, 1}
		cur := 1
		for i, v := range vals {
			if v == output.SupportsHDR {
				cur = i
				break
			}
		}
		output.SupportsHDR = vals[wrapIndex(cur+delta, len(vals))]
	case 20:
		// ICC uses text input via activateInspectorField
	}
	m.reflowAfterResize(m.selectedOutput, oldWidth, oldHeight)
	m.layoutChanged()
}

// workspaceStrategyChoices is the Strategy row's cycle. Off is not stored as a
// strategy: it clears Enabled and keeps the plan, so choosing a strategy again
// brings the saved settings back.
var workspaceStrategyChoices = []profile.WorkspaceStrategy{
	workspaceStrategyOff,
	profile.WorkspaceStrategyManual,
	profile.WorkspaceStrategySequential,
	profile.WorkspaceStrategyInterleave,
	profile.WorkspaceStrategyPerDisplay,
}

const workspaceStrategyOff profile.WorkspaceStrategy = "off"

func (m Model) workspaceStrategyChoice() profile.WorkspaceStrategy {
	if !m.workspaceEdit.Enabled {
		return workspaceStrategyOff
	}
	return blankStrategy(m.workspaceEdit.Strategy)
}

func workspaceStrategyLabel(strategy profile.WorkspaceStrategy) string {
	switch strategy {
	case workspaceStrategyOff:
		return "Off"
	case profile.WorkspaceStrategyManual:
		return "Manual"
	case profile.WorkspaceStrategyInterleave:
		return "Interleaved"
	case profile.WorkspaceStrategyPerDisplay:
		return "Per display"
	default:
		return "Sequential"
	}
}

func (m *Model) adjustWorkspaceField(delta int) {
	switch m.workspaceEdit.SelectedField {
	case 0:
		current := 0
		for idx, strategy := range workspaceStrategyChoices {
			if strategy == m.workspaceStrategyChoice() {
				current = idx
				break
			}
		}
		next := workspaceStrategyChoices[wrapIndex(current+delta, len(workspaceStrategyChoices))]
		if m.workspaceEdit.Strategy == profile.WorkspaceStrategySequential && m.workspaceEdit.GroupSize > 0 {
			m.workspaceEdit.LastSequentialGroupSize = m.workspaceEdit.GroupSize
		}
		if next == workspaceStrategyOff {
			m.workspaceEdit.Enabled = false
			return
		}
		m.workspaceEdit.Enabled = true
		if next == profile.WorkspaceStrategySequential && m.workspaceEdit.Strategy != profile.WorkspaceStrategySequential {
			if m.workspaceEdit.LastSequentialGroupSize <= 0 {
				m.workspaceEdit.LastSequentialGroupSize = defaultWorkspaceGroupSize
			}
			m.workspaceEdit.GroupSize = m.workspaceEdit.LastSequentialGroupSize
		}
		if next == profile.WorkspaceStrategyManual && !m.workspaceEdit.ManualRulesInitialized {
			m.workspaceEdit.Rules = m.materializeManualWorkspaceRules()
			m.workspaceEdit.ManualRulesInitialized = len(m.workspaceEdit.Rules) > 0
		}
		m.workspaceEdit.Strategy = next
	case 1:
		if !m.workspaceEdit.Enabled {
			return
		}
		if m.workspaceEdit.Strategy == profile.WorkspaceStrategyPerDisplay {
			next := m.workspaceEdit.settings().PerDisplaySlots() + delta
			if next < 1 || next > profile.PerDisplayBlockSize {
				return
			}
			m.workspaceEdit.SlotsPerDisplay = next
			return
		}
		next := adjustPositiveInt(m.workspaceEdit.MaxWorkspaces, delta)
		if m.workspaceEdit.Strategy == profile.WorkspaceStrategyManual {
			m.resizeManualWorkspaceRules(next)
		}
		m.workspaceEdit.MaxWorkspaces = next
	case 2:
		if !m.workspaceEdit.Enabled || m.workspaceEdit.Strategy != profile.WorkspaceStrategySequential {
			return
		}
		m.workspaceEdit.GroupSize = adjustPositiveInt(m.workspaceEdit.GroupSize, delta)
		m.workspaceEdit.LastSequentialGroupSize = m.workspaceEdit.GroupSize
	case 3:
		if m.workspaceEdit.Enabled && m.workspaceEdit.Strategy != profile.WorkspaceStrategyManual && !m.perDisplayDelegated() {
			m.workspaceEdit.PersistAll = !m.workspaceEdit.PersistAll
		}
	}
}

func (m Model) workspaceItemCount() int {
	return len(workspaceFields) + m.workspaceListItemCount()
}

func (m Model) workspaceListItemCount() int {
	if !m.workspaceEdit.Enabled {
		return 0
	}
	if m.workspaceEdit.Strategy == profile.WorkspaceStrategyManual {
		return len(m.workspaceEdit.Rules)
	}
	return len(m.workspaceEdit.MonitorOrder)
}

func (m *Model) setWorkspaceSelection(selected int) {
	total := m.workspaceItemCount()
	if total <= 0 {
		m.workspaceEdit.SelectedField = 0
		m.workspaceEdit.SelectedOrder = 0
		return
	}
	m.workspaceEdit.SelectedField = clampInt(selected, 0, total-1)
	if m.workspaceEdit.SelectedField >= len(workspaceFields) {
		m.workspaceEdit.SelectedOrder = m.workspaceEdit.SelectedField - len(workspaceFields)
	}
}

func (m *Model) moveWorkspaceSelection(delta int, wrap bool) {
	total := m.workspaceItemCount()
	if total <= 0 {
		return
	}
	next := m.workspaceEdit.SelectedField + delta
	if wrap {
		next = wrapIndex(next, total)
	}
	m.setWorkspaceSelection(next)
}

func (m Model) workspacePageStep() int {
	inner := m.workspaceSettingsRect().inner(m.styles.activePane)
	return max(1, inner.h-2)
}

func (m *Model) adjustWorkspaceItem(delta int) {
	if m.workspaceEdit.Strategy == profile.WorkspaceStrategyManual {
		m.moveManualWorkspaceRule(delta)
		return
	}
	m.moveWorkspaceOrder(delta)
}

func (m Model) materializeManualWorkspaceRules() []profile.WorkspaceRule {
	settings := m.workspaceEdit.settings()
	settings.Enabled = true
	if settings.Strategy == profile.WorkspaceStrategyManual || settings.Strategy == "" {
		settings.Strategy = profile.WorkspaceStrategySequential
	}
	p := profile.Profile{Outputs: m.currentProfileOutputs(), Workspaces: settings}
	return normalizeManualWorkspaceDefaults(profile.ResolveWorkspaceRules(p, nil))
}

func (m Model) manualWorkspaceOutputKeys() []string {
	available := make(map[string]bool, len(m.editOutputs))
	for _, output := range m.editOutputs {
		if output.Enabled && output.MirrorOf == "" {
			available[output.Key] = true
		}
	}

	keys := make([]string, 0, len(available))
	seen := make(map[string]bool, len(available))
	for _, key := range m.workspaceEdit.MonitorOrder {
		if available[key] && !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	for _, output := range m.editOutputs {
		if available[output.Key] && !seen[output.Key] {
			keys = append(keys, output.Key)
			seen[output.Key] = true
		}
	}
	return keys
}

func (m Model) manualWorkspaceRuleOutputLabel(rule profile.WorkspaceRule) string {
	if rule.OutputKey != "" {
		if label := m.outputLabelForKey(rule.OutputKey); label != rule.OutputKey {
			return label
		}
	}
	return blankFallback(rule.OutputName, rule.OutputKey)
}

func (m *Model) moveManualWorkspaceRule(delta int) {
	idx := m.workspaceEdit.SelectedOrder
	if idx < 0 || idx >= len(m.workspaceEdit.Rules) {
		return
	}
	keys := m.manualWorkspaceOutputKeys()
	if len(keys) == 0 {
		return
	}

	rule := &m.workspaceEdit.Rules[idx]
	current := -1
	for pos, key := range keys {
		if key == rule.OutputKey {
			current = pos
			break
		}
	}
	if current < 0 {
		current = 0
		if delta < 0 {
			current = len(keys) - 1
		}
	} else {
		current = wrapIndex(current+delta, len(keys))
	}

	rule.OutputKey = keys[current]
	rule.OutputName = outputConnector(keys[current], m.currentProfileOutputs())
	m.workspaceEdit.Rules = normalizeManualWorkspaceDefaults(m.workspaceEdit.Rules)
}

func (m *Model) resizeManualWorkspaceRules(maximum int) {
	byWorkspace := make(map[string]profile.WorkspaceRule, len(m.workspaceEdit.Rules))
	named := make([]profile.WorkspaceRule, 0, len(m.workspaceEdit.Rules))
	for _, rule := range m.workspaceEdit.Rules {
		number, err := strconv.Atoi(strings.TrimSpace(rule.Workspace))
		if err != nil || number < 1 {
			named = append(named, rule)
			continue
		}
		if number <= maximum {
			byWorkspace[strconv.Itoa(number)] = rule
		}
	}

	keys := m.manualWorkspaceOutputKeys()
	rules := make([]profile.WorkspaceRule, 0, maximum+len(named))
	for number := 1; number <= maximum; number++ {
		workspace := strconv.Itoa(number)
		rule, ok := byWorkspace[workspace]
		if !ok {
			rule.Workspace = workspace
			if len(keys) > 0 {
				rule.OutputKey = keys[0]
				rule.OutputName = outputConnector(keys[0], m.currentProfileOutputs())
			}
		}
		rules = append(rules, rule)
	}
	rules = append(rules, named...)
	m.workspaceEdit.Rules = normalizeManualWorkspaceDefaults(rules)
}

func normalizeManualWorkspaceDefaults(rules []profile.WorkspaceRule) []profile.WorkspaceRule {
	normalized := append([]profile.WorkspaceRule(nil), rules...)
	sort.SliceStable(normalized, func(i, j int) bool {
		left, leftErr := strconv.Atoi(strings.TrimSpace(normalized[i].Workspace))
		right, rightErr := strconv.Atoi(strings.TrimSpace(normalized[j].Workspace))
		if leftErr == nil && rightErr == nil {
			return left < right
		}
		if leftErr == nil {
			return true
		}
		if rightErr == nil {
			return false
		}
		return normalized[i].Workspace < normalized[j].Workspace
	})

	seen := make(map[string]bool, len(normalized))
	for idx := range normalized {
		target := normalized[idx].OutputKey
		if target == "" {
			target = normalized[idx].OutputName
		}
		normalized[idx].Default = false
		if target != "" && !seen[target] {
			normalized[idx].Default = true
			normalized[idx].Persistent = true
			seen[target] = true
		}
	}
	return normalized
}

// perDisplayDelegated reports whether Omarchy, not hyprmoncfg, runs the
// per-display workspaces being edited. Omarchy then picks each display's
// block and which workspaces stay open, so those controls are inert.
func (m Model) perDisplayDelegated() bool {
	return m.workspaceEdit.Enabled && m.workspaceEdit.Strategy == profile.WorkspaceStrategyPerDisplay && profile.PerDisplayDelegate() != ""
}

func (m *Model) moveWorkspaceOrder(delta int) {
	if m.perDisplayDelegated() {
		return
	}
	idx := m.workspaceEdit.SelectedOrder
	next := idx + delta
	if idx < 0 || idx >= len(m.workspaceEdit.MonitorOrder) || next < 0 || next >= len(m.workspaceEdit.MonitorOrder) {
		return
	}
	m.workspaceEdit.MonitorOrder[idx], m.workspaceEdit.MonitorOrder[next] = m.workspaceEdit.MonitorOrder[next], m.workspaceEdit.MonitorOrder[idx]
	m.workspaceEdit.SelectedOrder = next
	m.workspaceEdit.SelectedField = len(workspaceFields) + next
}

func (m Model) currentProfile(name string) profile.Profile {
	p := profile.New(name, m.currentProfileOutputs())
	p.Workspaces = m.workspaceEdit.settings()
	p.DisableUnknownOutputs = m.disableUnknownOutputs
	p.Exec = m.currentProfileExec(name)
	p.Normalize()
	return p
}

func (m Model) currentProfileExec(name string) string {
	if exec := strings.TrimSpace(m.draftExec); exec != "" {
		return exec
	}
	if existing, ok := m.profileByName(name); ok {
		return existing.Exec
	}
	return ""
}

func (m Model) currentProfileOutputs() []profile.OutputConfig {
	outputs := make([]profile.OutputConfig, 0, len(m.editOutputs))
	for _, output := range m.editOutputs {
		outputs = append(outputs, output.profileOutput())
	}
	return outputs
}

func (m *Model) revalidate() {
	m.layoutErr = apply.ValidateLayout(m.currentProfileOutputs())
}

func (m *Model) layoutChanged() {
	m.markDirty()
	m.revalidate()
}

func (m *Model) nudgeSelectedOutput(dx, dy int, snapThreshold int) tea.Cmd {
	m.moveSelectedOutput(dx, dy)
	return m.showSnapHint(m.previewSelectedSnap(snapThreshold))
}

func liveConfigSignature(monitors []hypr.Monitor, lidState lid.State) string {
	return profile.MonitorStateHash(monitors) + "|lid=" + string(lidState)
}

func (m Model) liveConfigSignature() string {
	return liveConfigSignature(m.monitors, m.lidState)
}

// restartDaemonCmd hands the running daemon over to the installed build. The
// package manager cannot do this: it installs as root, while the daemon is a
// user service only the session can restart.
func (m *Model) restartDaemonCmd() tea.Cmd {
	if !m.daemonNeedsRestart() {
		return nil
	}
	m.setStatusOK("Restarting the daemon...")

	return tea.Sequence(
		func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, "systemctl", "--user", "restart", "hyprmoncfgd.service").CombinedOutput()
			if err != nil {
				detail := strings.TrimSpace(string(out))
				if detail == "" {
					detail = err.Error()
				}
				return daemonRestartMsg{err: fmt.Errorf("restart hyprmoncfgd: %s", detail)}
			}
			return daemonRestartMsg{}
		},
		m.refreshCmd(true),
	)
}

func (m Model) refreshCmd(background bool) tea.Cmd {
	client := m.client
	store := m.store
	ipcClient := m.ipc
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		daemon := daemonReachable(ctx, ipcClient)
		// A failure that is not a timeout means the connection is gone, not
		// that the daemon is: reconnect before calling it stopped.
		var replacement *ipc.Client
		if ipcClient != nil && !daemon.ok && !daemon.unknown {
			if replacement = redialDaemon(ctx); replacement != nil {
				daemon = daemonReachable(ctx, replacement)
			}
		}
		daemonOK, daemonUnknown, daemonVersion, profileOverride := daemon.ok, daemon.unknown, daemon.version, daemon.profileOverride

		monitors, err := client.Monitors(ctx)
		if err != nil {
			return refreshMsg{daemonOK: daemonOK, daemonUnknown: daemonUnknown, daemonVersion: daemonVersion, profileOverride: profileOverride, daemonClient: replacement, background: background, err: err}
		}
		profiles, err := store.List()
		if err != nil {
			return refreshMsg{daemonOK: daemonOK, daemonUnknown: daemonUnknown, daemonVersion: daemonVersion, profileOverride: profileOverride, daemonClient: replacement, background: background, err: err}
		}
		workspaceRules, err := client.WorkspaceRules(ctx)
		if err != nil {
			return refreshMsg{daemonOK: daemonOK, daemonUnknown: daemonUnknown, daemonVersion: daemonVersion, profileOverride: profileOverride, daemonClient: replacement, background: background, err: err}
		}
		workspaces, err := client.Workspaces(ctx)
		if err != nil {
			return refreshMsg{daemonOK: daemonOK, daemonUnknown: daemonUnknown, daemonVersion: daemonVersion, profileOverride: profileOverride, daemonClient: replacement, background: background, err: err}
		}
		lidState, err := lid.ReadState(ctx)
		if err != nil {
			lidState = lid.Unknown
		}

		return refreshMsg{
			monitors:        monitors,
			profiles:        profiles,
			workspaceRules:  workspaceRules,
			workspaces:      workspaces,
			lidState:        lidState,
			daemonOK:        daemonOK,
			daemonUnknown:   daemonUnknown,
			daemonVersion:   daemonVersion,
			profileOverride: profileOverride,
			fallbacks:       daemon.fallbacks,
			rotation:        daemon.rotation,
			daemonPriority:  daemon.priority,
			daemonRenames:   daemon.renames,
			daemonClient:    replacement,
			background:      background,
		}
	}
}

// daemonReachable answers whether the daemon is running. A daemon that is busy
// applying a profile can miss the deadline while being perfectly alive, so a
// timeout or compositor_busy reply reports "unknown" and leaves the last answer
// standing; a busy reply does not mean the connection needs to be replaced.
type daemonProbe struct {
	ok, unknown     bool
	version         string
	profileOverride string
	fallbacks       map[string]appstatus.MonitorFallback
	rotation        *appstatus.Rotation
	priority        bool
	renames         bool
}

func daemonReachable(ctx context.Context, client *ipc.Client) daemonProbe {
	if client == nil {
		return daemonProbe{}
	}

	probeCtx, cancel := context.WithTimeout(ctx, daemonProbeTimeout)
	defer cancel()
	document, err := client.Status(probeCtx)
	if err != nil {
		// A daemon that answers with an error is alive on this connection.
		// Replacing the connection would orphan any preview it owns, so a
		// panel would offer Keep for a preview this TUI is still confirming.
		var reply *ipc.ResponseError
		return daemonProbe{unknown: isTimeout(err) || errors.Is(err, ipc.ErrCompositorBusy) || errors.As(err, &reply)}
	}
	probe := daemonProbe{
		ok:              true,
		version:         strings.TrimSpace(document.Version),
		profileOverride: strings.TrimSpace(document.Daemon.ProfileOverride),
		rotation:        document.Rotation,
		priority:        document.Daemon.PrioritySupported,
		renames:         document.Daemon.RenameSupported,
	}
	for _, monitor := range document.Monitors {
		if monitor.Fallback != nil {
			if probe.fallbacks == nil {
				probe.fallbacks = map[string]appstatus.MonitorFallback{}
			}
			probe.fallbacks[monitor.Name] = *monitor.Fallback
		}
	}
	return probe
}

// redialDaemon reconnects after the daemon was restarted, which the connection
// dialed at startup cannot survive. Without this a restart, an upgrade, or a
// crash would leave the session reporting a stopped daemon until it is
// relaunched.
func redialDaemon(ctx context.Context) *ipc.Client {
	path, err := ipc.SocketPath()
	if err != nil {
		return nil
	}
	dialCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	client, err := ipc.Dial(dialCtx, path)
	if err != nil {
		return nil
	}

	probeCtx, probeCancel := context.WithTimeout(ctx, daemonProbeTimeout)
	defer probeCancel()
	var reply *ipc.ResponseError
	if _, err := client.Status(probeCtx); err != nil && !errors.Is(err, ipc.ErrCompositorBusy) && !errors.As(err, &reply) {
		_ = client.Close()
		return nil
	}
	return client
}

const daemonProbeTimeout = 3 * time.Second

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func (m Model) saveCmd(p profile.Profile) tea.Cmd {
	if m.ipc != nil {
		client := m.ipc
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := client.Save(ctx, ipc.SaveParams{Profile: p}); err != nil {
				return saveMsg{err: err}
			}
			return saveMsg{name: p.Name}
		}
	}
	store := m.store
	return func() tea.Msg {
		if err := profileio.SaveWithSidecars(store, p); err != nil {
			return saveMsg{err: err}
		}
		return saveMsg{name: p.Name}
	}
}

func (m Model) saveProfileCmd(p profile.Profile) tea.Cmd {
	if m.ipc != nil {
		client := m.ipc
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := client.Save(ctx, ipc.SaveParams{Profile: p}); err != nil {
				return saveMsg{name: p.Name, err: err, profileTab: true}
			}
			return saveMsg{name: p.Name, profileTab: true}
		}
	}
	store := m.store
	return func() tea.Msg {
		if err := profileio.SaveWithSidecars(store, p); err != nil {
			return saveMsg{name: p.Name, err: err, profileTab: true}
		}
		return saveMsg{name: p.Name, profileTab: true}
	}
}

func (m Model) deleteCmd(name string) tea.Cmd {
	if m.ipc != nil {
		client := m.ipc
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := client.Delete(ctx, name); err != nil {
				return deleteMsg{name: name, err: err}
			}
			return deleteMsg{name: name}
		}
	}
	store := m.store
	return func() tea.Msg {
		if err := store.Delete(name); err != nil {
			return deleteMsg{name: name, err: err}
		}
		return deleteMsg{name: name}
	}
}

func (m Model) renameCmd(name, newName string) tea.Cmd {
	if m.ipc != nil {
		client := m.ipc
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return renameMsg{name: name, newName: newName, err: client.Rename(ctx, name, newName)}
		}
	}
	store := m.store
	return func() tea.Msg {
		_, err := store.Rename(name, newName)
		return renameMsg{name: name, newName: newName, err: err}
	}
}

func (m Model) setProfileAutomaticCmd(enabled bool) tea.Cmd {
	client := m.ipc
	return func() tea.Msg {
		if client == nil {
			return profileAutoMsg{enabled: enabled, err: errors.New("automatic profile selection requires the daemon")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		return profileAutoMsg{enabled: enabled, err: client.SetProfileAuto(ctx, enabled)}
	}
}

func (m Model) applyCmd(p profile.Profile, allowUnmanagedOverwrite ...bool) tea.Cmd {
	if m.ipc != nil {
		client := m.ipc
		guard := m.remoteGuard
		if guard != nil {
			guard.begin()
		}
		return func() tea.Msg {
			if guard != nil {
				defer guard.finish()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			transaction, err := client.Preview(ctx, ipc.PreviewParams{
				Profile: &p,
			})
			if err != nil {
				return applyMsg{profile: p, remote: true, err: err}
			}
			if guard != nil {
				guard.arm(transaction.ID)
			}
			return applyMsg{
				profile:       transaction.Profile,
				transactionID: transaction.ID,
				deadline:      transaction.Deadline,
				remote:        true,
			}
		}
	}

	client := m.client
	engine := m.engine
	saved := m.profiles
	guard := m.revertGuard
	if guard != nil {
		guard.begin()
	}
	return func() tea.Msg {
		if guard != nil {
			defer guard.finish()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		monitors, err := client.Monitors(ctx)
		if err != nil {
			return applyMsg{profile: p, err: err}
		}
		// Like the daemon, place saved displays on another unit of the same
		// model; the daemon does this itself for a remote preview.
		applyProfile, _ := profile.BindModelMatches(p, monitors, saved)
		if state, err := lid.ReadState(ctx); err == nil && state == lid.Closed {
			applyProfile, _ = profile.ApplyClosedLidPolicy(applyProfile, monitors)
		}
		snapshot, err := engine.Apply(ctx, applyProfile, monitors, apply.ApplyModeInteractive)
		if err != nil {
			return applyMsg{profile: p, err: err}
		}
		if guard != nil {
			guard.arm(snapshot)
		}
		return applyMsg{profile: applyProfile, snapshot: snapshot}
	}
}

func (m *Model) armPendingRevert(snapshot apply.RevertState) {
	if m.revertGuard == nil {
		m.revertGuard = &pendingRevertGuard{}
	}
	m.revertGuard.arm(snapshot)
}

func (m *Model) disarmPendingRevert() {
	if m.revertGuard != nil {
		m.revertGuard.disarm()
	}
}

func (m *Model) armPendingRemote(transactionID string) {
	if m.remoteGuard == nil {
		m.remoteGuard = &pendingRemoteGuard{}
	}
	m.remoteGuard.arm(transactionID)
}

func (m *Model) disarmPendingRemote() {
	if m.remoteGuard != nil {
		m.remoteGuard.disarm()
	}
}

func (m Model) RevertPending(ctx context.Context) error {
	if m.remoteGuard != nil {
		transactionID, armed, err := m.remoteGuard.pending(ctx)
		if err != nil {
			return err
		}
		if armed {
			if m.ipc == nil {
				return errors.New("cannot revert daemon transaction without IPC connection")
			}
			if err := m.ipc.Revert(ctx, transactionID); err != nil && !errors.Is(err, ipc.ErrTransactionUnavailable) {
				return err
			}
			m.remoteGuard.disarm()
		}
	}
	if m.revertGuard == nil {
		return nil
	}
	snapshot, armed, err := m.revertGuard.pending(ctx)
	if err != nil || !armed {
		return err
	}
	if err := m.engine.Revert(ctx, snapshot); err != nil {
		return err
	}
	m.revertGuard.disarm()
	return nil
}

func (g *pendingRevertGuard) begin() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inFlight == 0 {
		g.idle = make(chan struct{})
	}
	g.inFlight++
}

func (g *pendingRevertGuard) finish() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.inFlight--
	if g.inFlight == 0 {
		close(g.idle)
		g.idle = nil
	}
}

func (g *pendingRevertGuard) arm(snapshot apply.RevertState) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.snapshot = snapshot
	g.armed = true
}

func (g *pendingRevertGuard) disarm() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = false
}

func (g *pendingRevertGuard) pending(ctx context.Context) (apply.RevertState, bool, error) {
	for {
		g.mu.Lock()
		if g.inFlight == 0 {
			snapshot := g.snapshot
			armed := g.armed
			g.mu.Unlock()
			return snapshot, armed, nil
		}
		idle := g.idle
		g.mu.Unlock()

		select {
		case <-idle:
		case <-ctx.Done():
			return apply.RevertState{}, false, ctx.Err()
		}
	}
}

func (g *pendingRevertGuard) isArmed() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.armed
}

func (g *pendingRemoteGuard) begin() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inFlight == 0 {
		g.idle = make(chan struct{})
	}
	g.inFlight++
}

func (g *pendingRemoteGuard) finish() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.inFlight--
	if g.inFlight == 0 {
		close(g.idle)
		g.idle = nil
	}
}

func (g *pendingRemoteGuard) arm(transactionID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.transactionID = transactionID
	g.armed = true
}

func (g *pendingRemoteGuard) disarm() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = false
	g.transactionID = ""
}

func (g *pendingRemoteGuard) pending(ctx context.Context) (string, bool, error) {
	for {
		g.mu.Lock()
		if g.inFlight == 0 {
			transactionID := g.transactionID
			armed := g.armed
			g.mu.Unlock()
			return transactionID, armed, nil
		}
		idle := g.idle
		g.mu.Unlock()

		select {
		case <-idle:
		case <-ctx.Done():
			return "", false, ctx.Err()
		}
	}
}

func (m Model) postApply(p profile.Profile) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	return m.engine.PostApply(ctx, p)
}

func (m Model) confirmPending(pending pendingApply) error {
	if pending.remote {
		if m.ipc == nil {
			return errors.New("cannot confirm daemon transaction without IPC connection")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return m.ipc.Confirm(ctx, pending.transactionID)
	}
	return m.postApply(pending.profile)
}

func (m Model) revertCmd(pending pendingApply, reason string) tea.Cmd {
	if pending.remote {
		client := m.ipc
		guard := m.remoteGuard
		if guard != nil {
			guard.begin()
		}
		return func() tea.Msg {
			if guard != nil {
				defer guard.finish()
			}
			if client == nil {
				return revertMsg{err: errors.New("cannot revert daemon transaction without IPC connection"), reason: reason}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := client.Revert(ctx, pending.transactionID)
			if errors.Is(err, ipc.ErrTransactionUnavailable) {
				err = nil
			}
			if err == nil && guard != nil {
				guard.disarm()
			}
			return revertMsg{err: err, reason: reason}
		}
	}

	engine := m.engine
	guard := m.revertGuard
	if guard != nil {
		guard.begin()
	}
	return func() tea.Msg {
		if guard != nil {
			defer guard.finish()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := engine.Revert(ctx, pending.snapshot)
		if err == nil && guard != nil {
			guard.disarm()
		}
		return revertMsg{err: err, reason: reason}
	}
}

func (m Model) layoutFieldValue(output editableOutput, field int) string {
	switch field {
	case 0:
		return boolText(output.Enabled)
	case 1:
		return resolutionKey(output.DisplayMode())
	case fieldRefresh:
		return refreshLabel(output.Refresh, 1)
	case 2:
		return scaling.Format(output.Scale)
	case 3:
		if output.Bitdepth == 0 {
			return "8"
		}
		return fmt.Sprintf("%d", output.Bitdepth)
	case 4:
		if output.CM == "" {
			return "srgb"
		}
		return output.CM
	case 5:
		return vrrLabel(output.VRR)
	case 6:
		return rotationLabel(output, m.rotation)
	case 7:
		return fmt.Sprintf("%d", output.X)
	case 8:
		return fmt.Sprintf("%d", output.Y)
	case 9:
		if output.MirrorOf == "" {
			return "None"
		}
		for _, other := range m.editOutputs {
			if other.Key == output.MirrorOf {
				return other.displayModelLabel()
			}
		}
		return output.MirrorOf
	case 10:
		return fmt.Sprintf("%.2f", sdrMultiplier(output.SDRBrightness))
	case 11:
		return fmt.Sprintf("%.2f", sdrMultiplier(output.SDRSaturation))
	case 12:
		return fmt.Sprintf("%.3f", output.SDRMinLuminance)
	case 13:
		return fmt.Sprintf("%d", output.SDRMaxLuminance)
	case 14:
		if output.SDREOTF == "" {
			return "default"
		}
		return output.SDREOTF
	case 15:
		return fmt.Sprintf("%.3f", output.MinLuminance)
	case 16:
		return fmt.Sprintf("%d", output.MaxLuminance)
	case 17:
		return fmt.Sprintf("%d", output.MaxAvgLuminance)
	case 18:
		return triStateLabel(output.SupportsWideColor)
	case 19:
		return triStateLabel(output.SupportsHDR)
	case 20:
		if output.ICC == "" {
			return "None"
		}
		return output.ICC
	default:
		return ""
	}
}

func (m Model) layoutFieldIssue(output editableOutput, field int) (string, bool) {
	switch field {
	case 1:
		if output.ModeUnsupported || output.ModeIndex < 0 || (len(output.Modes) > 0 && output.ModeIndex >= len(output.Modes)) {
			return "unsupported", true
		}
	case 2:
		if output.Enabled && !scaling.Sharp(output.Width, output.Height, output.Scale) {
			return "Blurry", true
		}
	case 3:
		if output.Bitdepth != 0 && output.Bitdepth != 8 && output.Bitdepth != 10 {
			return "invalid", true
		}
	case 4:
		if !validStringOption(output.CM, "", "srgb", "auto", "wide", "hdr", "hdredid", "dcip3", "dp3", "adobe", "edid") {
			return "invalid", true
		}
	case 5:
		if !profile.ValidVRRMode(output.VRR) {
			return "invalid", true
		}
	case 6:
		if output.Transform < 0 || output.Transform > 7 {
			return "invalid", true
		}
	case 9:
		if output.MirrorOf != "" {
			if output.MirrorOf == output.Key {
				return "self mirror", true
			}
			if !m.outputKeyExists(output.MirrorOf) {
				return "missing target", true
			}
		}
	case 10:
		if output.SDRBrightness < 0 || output.SDRBrightness > 3 {
			return "out of range", true
		}
	case 11:
		if output.SDRSaturation < 0 || output.SDRSaturation > 3 {
			return "out of range", true
		}
	case 12:
		if output.SDRMinLuminance < 0 || output.SDRMinLuminance > 1 {
			return "out of range", true
		}
	case 13:
		if output.SDRMaxLuminance < 0 || output.SDRMaxLuminance > 1000 {
			return "out of range", true
		}
	case 14:
		if !validStringOption(output.SDREOTF, "", "default", "gamma22", "srgb") {
			return "invalid", true
		}
	case 15:
		if output.MinLuminance < 0 || output.MinLuminance > 1000 {
			return "out of range", true
		}
	case 16:
		if output.MaxLuminance < 0 || output.MaxLuminance > 2000 {
			return "out of range", true
		}
	case 17:
		if output.MaxAvgLuminance < 0 || output.MaxAvgLuminance > 2000 {
			return "out of range", true
		}
	case 18:
		if output.SupportsWideColor < -1 || output.SupportsWideColor > 1 {
			return "invalid", true
		}
	case 19:
		if output.SupportsHDR < -1 || output.SupportsHDR > 1 {
			return "invalid", true
		}
	case 20:
		icc := strings.TrimSpace(output.ICC)
		if icc != "" && !filepath.IsAbs(icc) {
			return "needs abs path", true
		}
	}
	return "", false
}

func (m Model) outputKeyExists(key string) bool {
	for _, output := range m.editOutputs {
		if output.Key == key {
			return true
		}
	}
	return false
}

func validStringOption(value string, allowed ...string) bool {
	value = strings.TrimSpace(value)
	for _, option := range allowed {
		if value == option {
			return true
		}
	}
	return false
}

func (m Model) workspaceFieldValue(field int) string {
	if field > 0 && !m.workspaceEdit.Enabled {
		return "—"
	}
	switch field {
	case 3:
		if m.workspaceEdit.Strategy == profile.WorkspaceStrategyManual {
			return "Custom (per rule)"
		}
		if m.perDisplayDelegated() {
			return "Set by Omarchy"
		}
		if m.workspaceEdit.PersistAll {
			return "All assigned"
		}
		return "First per display"
	case 0:
		return workspaceStrategyLabel(m.workspaceStrategyChoice())
	case 1:
		if m.workspaceEdit.Strategy == profile.WorkspaceStrategyPerDisplay {
			return fmt.Sprintf("%d per display", m.workspaceEdit.settings().PerDisplaySlots())
		}
		return fmt.Sprintf("%d", m.workspaceEdit.MaxWorkspaces)
	case 2:
		if m.workspaceEdit.Strategy != profile.WorkspaceStrategySequential {
			return "—"
		}
		return fmt.Sprintf("%d", m.workspaceEdit.GroupSize)
	default:
		return ""
	}
}

func outputDisplayLabel(key string, outputs []profile.OutputConfig) string {
	for _, o := range outputs {
		if o.Key == key {
			if label := strings.TrimSpace(o.Make + " " + o.Model); label != "" {
				return label
			}
			return o.Name
		}
	}
	return key
}

func outputConnector(key string, outputs []profile.OutputConfig) string {
	for _, o := range outputs {
		if o.Key == key {
			return o.Name
		}
	}
	return key
}

func (m Model) outputLabelForKey(key string) string {
	return outputDisplayLabel(key, m.currentProfileOutputs())
}

func (m Model) findLiveMonitor(output profile.OutputConfig) (hypr.Monitor, bool) {
	return profile.NewMonitorResolver(m.monitors).ResolveOutput(output)
}

func (m *Model) setStatusErr(msg string) {
	m.status = msg
	m.statusErr = true
}

func (m *Model) setStatusOK(msg string) {
	m.status = msg
	m.statusErr = false
}

func (m *Model) notifyUser(msg string, isErr bool) tea.Cmd {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return nil
	}
	m.toastSeq++
	token := m.toastSeq
	m.toast = &toastState{
		message: msg,
		err:     isErr,
		token:   token,
	}
	return clearToastCmd(token)
}

func (m *Model) markDirty() {
	m.dirty = true
	m.draftSaved = false
}

func (m *Model) markClean() {
	m.dirty = false
	m.draftSaved = false
}

func editableOutputFromProfile(saved profile.OutputConfig, live hypr.Monitor, hasLive bool) editableOutput {
	output := editableOutput{
		Key:               saved.Key,
		MatchKey:          saved.MatchIdentity(),
		Name:              saved.Name,
		Description:       saved.Description,
		Make:              saved.Make,
		Model:             saved.Model,
		Serial:            saved.Serial,
		Enabled:           saved.Enabled,
		Width:             saved.Width,
		Height:            saved.Height,
		Refresh:           saved.Refresh,
		X:                 saved.X,
		Y:                 saved.Y,
		Scale:             scaling.Round(scaling.Clamp(saved.Scale)),
		VRR:               saved.VRR,
		Transform:         saved.Transform,
		RotationAuto:      saved.RotationAuto,
		RotationUpright:   saved.RotationUpright,
		IsInternal:        isInternalOutputName(saved.Name),
		MirrorOf:          saved.MirrorOf,
		Bitdepth:          saved.Bitdepth,
		CM:                saved.CM,
		SDRBrightness:     saved.SDRBrightness,
		SDRSaturation:     saved.SDRSaturation,
		SDRMinLuminance:   saved.SDRMinLuminance,
		SDRMaxLuminance:   saved.SDRMaxLuminance,
		MinLuminance:      saved.MinLuminance,
		MaxLuminance:      saved.MaxLuminance,
		SupportsWideColor: saved.SupportsWideColor,
		SupportsHDR:       saved.SupportsHDR,
		MaxAvgLuminance:   saved.MaxAvgLuminance,
		SDREOTF:           saved.SDREOTF,
		ICC:               saved.ICC,
	}

	mode := saved.NormalizedMode()
	if hasLive {
		output.Description = live.Description
		output.PhysicalWidth = live.PhysicalWidth
		output.PhysicalHeight = live.PhysicalHeight
		output.Focused = live.Focused
		output.DPMSStatus = live.DPMSStatus
		output.IsInternal = live.IsInternal()
		output.ActiveWorkspace = live.ActiveWorkspace.Name
		output.Modes = normalizeModes(live.AvailableModes, mode)
		output.HardwareModes = append([]string(nil), live.AvailableModes...)
		output.ModeUnsupported = len(live.AvailableModes) > 0 && indexOf(live.AvailableModes, mode) < 0
	} else {
		output.Modes = normalizeModes(nil, mode)
	}
	output.ModeIndex = indexOf(output.Modes, mode)
	if output.ModeIndex < 0 {
		output.ModeIndex = 0
	}
	if len(output.Modes) > 0 {
		output.applyMode(output.Modes[output.ModeIndex])
	}
	return output
}

func workspaceEditorFromSettings(settings profile.WorkspaceSettings, outputs []editableOutput) workspaceEditor {
	mirroredKeys := make(map[string]bool)
	for _, output := range outputs {
		if output.MirrorOf != "" {
			mirroredKeys[output.Key] = true
		}
	}

	order := append([]string(nil), settings.MonitorOrder...)
	if len(order) == 0 {
		order = workspaceOrderFromEditorRules(settings.Rules, outputs)
	}
	if len(order) == 0 {
		for _, output := range outputs {
			if output.MirrorOf == "" {
				order = append(order, output.Key)
			}
		}
	}

	seen := make(map[string]bool, len(order))
	normalized := make([]string, 0, len(outputs))
	for _, key := range order {
		if key == "" || seen[key] || mirroredKeys[key] {
			continue
		}
		normalized = append(normalized, key)
		seen[key] = true
	}
	for _, output := range outputs {
		if !seen[output.Key] && !mirroredKeys[output.Key] {
			normalized = append(normalized, output.Key)
			seen[output.Key] = true
		}
	}

	strategy := settings.Strategy
	if strategy == "" {
		if len(settings.Rules) > 0 {
			strategy = profile.WorkspaceStrategyManual
		} else {
			strategy = profile.DefaultWorkspaceStrategy()
		}
	}

	maxWorkspaces := settings.MaxWorkspaces
	if maxWorkspaces <= 0 {
		maxWorkspaces = 9
	}
	if strategy == profile.WorkspaceStrategyManual {
		if inferred := numericManualWorkspaceMaximum(settings.Rules); inferred > 0 {
			maxWorkspaces = inferred
		}
	}
	groupSize := settings.GroupSize
	if groupSize <= 0 {
		groupSize = defaultWorkspaceGroupSize
	}
	lastSequentialGroupSize := groupSize
	if strategy != profile.WorkspaceStrategySequential && lastSequentialGroupSize <= 1 {
		lastSequentialGroupSize = defaultWorkspaceGroupSize
	}

	return workspaceEditor{
		PersistAll:              settings.PersistAll,
		Enabled:                 settings.Enabled,
		Strategy:                strategy,
		MaxWorkspaces:           maxWorkspaces,
		SlotsPerDisplay:         settings.SlotsPerDisplay,
		GroupSize:               groupSize,
		LastSequentialGroupSize: lastSequentialGroupSize,
		MonitorOrder:            normalized,
		Rules:                   append([]profile.WorkspaceRule(nil), settings.Rules...),
		ManualRulesInitialized:  strategy == profile.WorkspaceStrategyManual && len(settings.Rules) > 0,
	}
}

func numericManualWorkspaceMaximum(rules []profile.WorkspaceRule) int {
	maximum := 0
	for _, rule := range rules {
		value, err := strconv.Atoi(strings.TrimSpace(rule.Workspace))
		if err == nil && value > maximum {
			maximum = value
		}
	}
	return maximum
}

func workspaceOrderFromEditorRules(rules []profile.WorkspaceRule, outputs []editableOutput) []string {
	if len(rules) == 0 || len(outputs) == 0 {
		return nil
	}

	byName := make(map[string]string, len(outputs))
	byKey := make(map[string]editableOutput, len(outputs))
	for _, output := range outputs {
		byName[output.Name] = output.Key
		byKey[output.Key] = output
	}

	order := make([]string, 0, len(rules))
	seen := make(map[string]bool, len(rules))
	for _, rule := range rules {
		key := strings.TrimSpace(rule.OutputKey)
		if _, ok := byKey[key]; !ok {
			if mapped, ok := byName[strings.TrimSpace(rule.OutputName)]; ok {
				key = mapped
			}
		}
		if key == "" || seen[key] {
			continue
		}
		if output, ok := byKey[key]; ok && output.MirrorOf == "" {
			order = append(order, key)
			seen[key] = true
		}
	}
	return order
}

func (w workspaceEditor) settings() profile.WorkspaceSettings {
	return profile.WorkspaceSettings{
		PersistAll:      w.PersistAll,
		Enabled:         w.Enabled,
		Strategy:        w.Strategy,
		MaxWorkspaces:   w.MaxWorkspaces,
		SlotsPerDisplay: w.SlotsPerDisplay,
		GroupSize:       w.GroupSize,
		MonitorOrder:    append([]string(nil), w.MonitorOrder...),
		Rules:           append([]profile.WorkspaceRule(nil), w.Rules...),
	}
}

func (o *editableOutput) applyMode(mode string) {
	width, height, refresh, ok := hypr.ParseMode(mode)
	if !ok {
		return
	}
	o.Width = width
	o.Height = height
	o.Refresh = refresh
}

func (o editableOutput) DisplayMode() string {
	if len(o.Modes) > 0 && o.ModeIndex >= 0 && o.ModeIndex < len(o.Modes) {
		return strings.TrimSpace(o.Modes[o.ModeIndex])
	}
	return hypr.FormatMode(o.Width, o.Height, o.Refresh)
}

func (o editableOutput) profileOutput() profile.OutputConfig {
	return profile.OutputConfig{
		Key:               o.Key,
		MatchKey:          o.MatchKey,
		Name:              o.Name,
		Description:       o.Description,
		Make:              o.Make,
		Model:             o.Model,
		Serial:            o.Serial,
		Enabled:           o.Enabled,
		Mode:              o.DisplayMode(),
		Width:             o.Width,
		Height:            o.Height,
		Refresh:           o.Refresh,
		X:                 o.X,
		Y:                 o.Y,
		Scale:             scaling.Round(scaling.Clamp(o.Scale)),
		VRR:               o.VRR,
		Transform:         o.Transform,
		RotationAuto:      o.RotationAuto,
		RotationUpright:   o.RotationUpright,
		MirrorOf:          o.MirrorOf,
		Bitdepth:          o.Bitdepth,
		CM:                o.CM,
		SDRBrightness:     o.SDRBrightness,
		SDRSaturation:     o.SDRSaturation,
		SDRMinLuminance:   o.SDRMinLuminance,
		SDRMaxLuminance:   o.SDRMaxLuminance,
		MinLuminance:      o.MinLuminance,
		MaxLuminance:      o.MaxLuminance,
		SupportsWideColor: o.SupportsWideColor,
		SupportsHDR:       o.SupportsHDR,
		MaxAvgLuminance:   o.MaxAvgLuminance,
		SDREOTF:           o.SDREOTF,
		ICC:               o.ICC,
	}
}

// spatial reports whether the output has a place on the canvas: it is on,
// shows its own image, and has a mode. An enabled output without a mode shows
// nothing, so it gets a row of its own instead of an invisible rectangle.
func (o editableOutput) spatial() bool {
	return o.Enabled && o.MirrorOf == "" && o.Width > 0 && o.Height > 0
}

func (o editableOutput) logicalSize() (int, int) {
	scale := scaling.Round(scaling.Clamp(o.Scale))
	width := int(math.Round(float64(o.Width) / scale))
	height := int(math.Round(float64(o.Height) / scale))
	if o.Transform%2 == 1 {
		width, height = height, width
	}
	return max(1, width), max(1, height)
}

func (o editableOutput) layoutSizeLabel() string {
	width, height := o.logicalSize()
	return fmt.Sprintf("%d x %d", width, height)
}

const unknownModelLabel = "(unknown)"

func (o editableOutput) displayModelLabel() string {
	if label := strings.TrimSpace(o.Make + " " + o.Model); label != "" {
		return label
	}
	if model := strings.TrimSpace(o.Model); model != "" {
		return model
	}
	// Hyprland may report a placeholder description (e.g. "mirror-0") for
	// monitors that are actively mirroring. Skip Description in that case.
	if o.MirrorOf == "" {
		if desc := strings.TrimSpace(o.Description); desc != "" {
			return desc
		}
	}
	return unknownModelLabel
}

func isInternalOutputName(name string) bool {
	return hypr.IsInternalConnector(name)
}

// cardLineRole says where a line belongs on a monitor card: identity at the
// top, the mode and placement at the bottom, workspaces as chips on the right.
type cardLineRole int

const (
	cardRoleName cardLineRole = iota
	cardRoleIssue
	cardRoleModel
	cardRoleMode
	cardRolePlacement
	cardRoleWorkspaces
)

type cardLine struct {
	text string
	fg   string
	bg   string
	bold bool
	role cardLineRole
	// workspaces carries the bare IDs behind a workspace line, which the
	// canvas draws as chips; text keeps the shared "1, 2, 3" form.
	workspaces []string
}

func (o editableOutput) cardModelLabel() string { return o.modelSizeLabel() }

func (o editableOutput) cardLines(maxLines int, fg string, muted string) []cardLine {
	return o.cardLinesWithIssue(maxLines, fg, muted, "", "")
}

func (o editableOutput) cardLinesWithIssue(maxLines int, fg string, muted string, issue string, issueFG string) []cardLine {
	if maxLines <= 0 {
		return nil
	}
	name := o.Name
	if issue != "" {
		name += " ⚠"
	}
	lines := []cardLine{{text: name, fg: fg, bold: true, role: cardRoleName}}
	if issue != "" {
		lines = append(lines, cardLine{text: "⚠ " + issue, fg: issueFG, bold: true, role: cardRoleIssue})
	}
	lines = append(lines,
		cardLine{text: o.modelSizeLabel(), fg: muted, role: cardRoleModel},
		cardLine{text: displayModeLabel(o.DisplayMode()), fg: muted, role: cardRoleMode},
		cardLine{text: o.placementLabel(), fg: muted, role: cardRolePlacement})
	return lines[:min(maxLines, len(lines))]
}

// newCanvasCells lays out the stage: a quiet dotted field the displays sit
// on. The dots mark space without competing with the cards or their text.
func (m Model) newCanvasCells(width, height int) [][]canvasCell {
	grid := make([][]canvasCell, height)
	p := m.styles.palette
	for y := 0; y < height; y++ {
		row := make([]canvasCell, width)
		for x := 0; x < width; x++ {
			cell := canvasCell{ch: ' ', fg: p.stageDot, bg: p.canvasBg}
			if y%3 == 1 && x%6 == 2 {
				cell.ch = '·'
			}
			row[x] = cell
		}
		grid[y] = row
	}
	return grid
}

func (m Model) canvasCardStyle(output editableOutput, selected bool) canvasCardColors {
	p := m.styles.palette
	colors := canvasCardColors{
		bg:     p.cardBg,
		border: p.cardBorder,
		fg:     p.cardFg,
		muted:  p.cardMuted,
	}
	if !output.Enabled {
		colors = canvasCardColors{
			bg:     p.cardDisabledBg,
			border: p.cardDisabledBorder,
			fg:     p.cardDisabledFg,
			muted:  p.cardDisabledMuted,
		}
	}
	if selected {
		colors = canvasCardColors{
			bg:     p.cardSelectedBg,
			border: p.cardSelectedBorder,
			fg:     p.cardSelectedFg,
			muted:  p.cardSelectedMuted,
		}
	}
	if _, ok := m.canvasOutputIssue(output); ok && !selected {
		colors.border = p.warning
	}
	if m.layoutErr != nil && m.isOutputOverlapping(output) && !selected {
		colors.border = "#FF0000"
		colors.fg = "#FF0000"
	}
	return colors
}

func (m Model) canvasOutputIssue(output editableOutput) (string, bool) {
	for idx := range layoutFields {
		if issue, ok := m.layoutFieldIssue(output, idx); ok {
			return issue, true
		}
	}
	if m.layoutErr != nil && m.isOutputOverlapping(output) {
		return "overlap", true
	}
	if m.liveWithoutMode(output.Name) {
		return "no usable signal", true
	}
	if fallback, ok := m.fallbacks[output.Name]; ok && output.Enabled {
		return "running " + fallback.Running, true
	}
	return "", false
}

// liveWithoutMode reports an output Hyprland has enabled but without a mode:
// it is connected and switched on, yet shows nothing.
func (m Model) liveWithoutMode(name string) bool {
	for _, live := range m.monitors {
		if live.Name == name {
			return !live.Disabled && (live.Width <= 0 || live.Height <= 0)
		}
	}
	return false
}

// paintCard draws one monitor as a screen on the stage. The connector and
// model sit at the top left with workspace chips on the right; the mode and
// placement sit at the bottom. The selected card takes a heavy border, so
// selection never depends on color alone. The caller supplies the body lines
// once the card knows how much room it can spare for them.
func paintCard(grid [][]canvasCell, rect canvasRect, emphasized bool, colors canvasCardColors, body func(maxLines, maxWidth int) []cardLine) {
	if len(grid) == 0 || len(grid[0]) == 0 {
		return
	}

	x1 := clampInt(rect.x, 0, len(grid[0])-1)
	y1 := clampInt(rect.y, 0, len(grid)-1)
	x2 := clampInt(rect.x+rect.w-1, 0, len(grid[0])-1)
	y2 := clampInt(rect.y+rect.h-1, 0, len(grid)-1)
	if x2-x1 < 2 || y2-y1 < 2 {
		return
	}

	for y := y1; y <= y2; y++ {
		for x := x1; x <= x2; x++ {
			grid[y][x] = canvasCell{ch: ' ', fg: colors.fg, bg: colors.bg}
		}
	}

	h, v, tl, tr, bl, br := '─', '│', '╭', '╮', '╰', '╯'
	if emphasized {
		h, v, tl, tr, bl, br = '━', '┃', '┏', '┓', '┗', '┛'
	}
	// Border cells keep the stage behind them: a card fill under the line
	// would show as a halo outside it, because a terminal draws box lines
	// through the middle of the cell.
	edge := func(ch rune) canvasCell {
		return canvasCell{ch: ch, fg: colors.border, bold: emphasized}
	}
	for x := x1 + 1; x < x2; x++ {
		grid[y1][x] = edge(h)
		grid[y2][x] = edge(h)
	}
	for y := y1 + 1; y < y2; y++ {
		grid[y][x1] = edge(v)
		grid[y][x2] = edge(v)
	}
	grid[y1][x1], grid[y1][x2], grid[y2][x1], grid[y2][x2] = edge(tl), edge(tr), edge(bl), edge(br)

	innerW := x2 - x1 - 1
	innerH := y2 - y1 - 1
	pad := 0
	if innerW >= 14 {
		pad = 1
	}
	left, right := x1+1+pad, x2-1-pad
	textW := right - left + 1

	lines := body(max(1, innerH), max(1, textW))
	chips, chipsOnNameRow := cardChipPlacement(lines, textW)
	if chipsOnNameRow {
		// The chips share the name row, which frees a row for the bottom block.
		lines = body(innerH+1, max(1, textW))
		chips, chipsOnNameRow = cardChipPlacement(lines, textW)
	}

	// Narrow cards cannot hold a left/right split; center what fits instead.
	if textW < 12 {
		rows := make([]cardLine, 0, len(lines))
		for _, line := range lines {
			if line.role == cardRoleWorkspaces {
				line.text = strings.Join(line.workspaces, ",")
			}
			rows = append(rows, line)
		}
		rows = rows[:min(len(rows), innerH)]
		startY := y1 + 1 + max(0, (innerH-len(rows))/2)
		for idx, line := range rows {
			paintCanvasTextCentered(grid, x1+1, x2-1, startY+idx, fitString(line.text, innerW), line.fg, colors.bg, line.bold)
		}
		return
	}

	var top, bottom []cardLine
	for _, line := range lines {
		switch line.role {
		case cardRoleWorkspaces:
			if !chipsOnNameRow {
				top = append(top, line)
			}
		case cardRoleMode, cardRolePlacement:
			bottom = append(bottom, line)
		default:
			top = append(top, line)
		}
	}
	for len(top)+len(bottom) > innerH && len(bottom) > 0 {
		bottom = bottom[:len(bottom)-1]
	}
	top = top[:min(len(top), innerH)]

	paintRow := func(y int, line cardLine) {
		if line.role == cardRoleWorkspaces {
			paintChips(grid, y, left, right, line, colors.bg, false)
			return
		}
		paintCanvasText(grid, left, right, y, fitString(line.text, textW), line.fg, colors.bg, line.bold)
	}
	for idx, line := range top {
		y := y1 + 1 + idx
		paintRow(y, line)
		if idx == 0 && chipsOnNameRow {
			paintChips(grid, y, left, right, chips, colors.bg, true)
		}
	}
	for idx, line := range bottom {
		paintRow(y2-len(bottom)+idx, line)
	}
}

// cardChipPlacement finds the workspace line and reports whether its chips fit
// to the right of the connector name.
func cardChipPlacement(lines []cardLine, width int) (cardLine, bool) {
	var name, chips cardLine
	haveName, haveChips := false, false
	for _, line := range lines {
		switch line.role {
		case cardRoleName:
			name, haveName = line, true
		case cardRoleWorkspaces:
			chips, haveChips = line, true
		}
	}
	if !haveName || !haveChips || len(chips.workspaces) == 0 {
		return chips, false
	}
	return chips, lipgloss.Width(name.text)+2+chipRunWidth(chips.workspaces, len(chips.workspaces)) <= width
}

// chipRunWidth is the width of the first n chips drawn side by side.
func chipRunWidth(ids []string, n int) int {
	width := 0
	for idx := 0; idx < n && idx < len(ids); idx++ {
		if idx > 0 {
			width++
		}
		width += lipgloss.Width(ids[idx]) + 2
	}
	return width
}

// paintChips draws workspace IDs as chips, left aligned or right aligned
// against the card edge, and ends with +N when they do not all fit.
func paintChips(grid [][]canvasCell, y, left, right int, line cardLine, cardBg string, alignRight bool) {
	ids := line.workspaces
	if len(ids) == 0 {
		return
	}
	width := right - left + 1
	shown := len(ids)
	overflow := ""
	for shown > 0 {
		overflow = ""
		if shown < len(ids) {
			overflow = fmt.Sprintf(" +%d", len(ids)-shown)
		}
		if chipRunWidth(ids, shown)+len(overflow) <= width {
			break
		}
		shown--
	}
	if shown == 0 {
		paintCanvasText(grid, left, right, y, fitString(fmt.Sprintf("+%d", len(ids)), width), line.fg, cardBg, true)
		return
	}
	total := chipRunWidth(ids, shown) + len(overflow)
	x := left
	if alignRight {
		x = right - total + 1
	}
	for idx := 0; idx < shown; idx++ {
		if idx > 0 {
			paintCanvasText(grid, x, right, y, " ", line.fg, cardBg, false)
			x++
		}
		chip := " " + ids[idx] + " "
		paintCanvasText(grid, x, right, y, chip, line.fg, blankFallback(line.bg, cardBg), true)
		x += lipgloss.Width(chip)
	}
	if overflow != "" {
		paintCanvasText(grid, x, right, y, overflow, line.fg, cardBg, true)
	}
}

// paintCanvasText writes left-aligned text between left and right.
func paintCanvasText(grid [][]canvasCell, left, right, y int, text string, fg string, bg string, bold bool) {
	if y < 0 || y >= len(grid) || left > right {
		return
	}
	x := left
	for _, r := range text {
		if x > right || x >= len(grid[y]) {
			return
		}
		if x >= 0 {
			grid[y][x] = canvasCell{ch: r, fg: fg, bg: bg, bold: bold}
		}
		x++
	}
}

func paintCanvasTextCentered(grid [][]canvasCell, left, right, y int, text string, fg string, bg string, bold bool) {
	if y < 0 || y >= len(grid) || left > right {
		return
	}
	runes := []rune(text)
	width := right - left + 1
	if len(runes) > width {
		runes = []rune(fitString(text, width))
	}
	start := left + max(0, (width-len(runes))/2)
	for idx, r := range runes {
		x := start + idx
		if x < left || x > right || x < 0 || x >= len(grid[y]) {
			continue
		}
		grid[y][x] = canvasCell{ch: r, fg: fg, bg: bg, bold: bold}
	}
}

// canvasSegment is one styled run in the canvas overlay strip.
type canvasSegment struct {
	text string
	fg   string
	bold bool
}

// paintCanvasSegments writes a styled strip along one canvas row. The layout
// always leaves the first row free of cards, so the strip never hides one.
func paintCanvasSegments(grid [][]canvasCell, y, left int, segments []canvasSegment) {
	if y < 0 || y >= len(grid) {
		return
	}
	x := left
	for _, segment := range segments {
		for _, r := range segment.text {
			if x < 0 || x >= len(grid[y]) {
				return
			}
			grid[y][x] = canvasCell{ch: r, fg: segment.fg, bg: grid[y][x].bg, bold: segment.bold}
			x++
		}
	}
}

// hiddenOutputSegments names the displays a canvas cannot draw: the ones this
// layout turns off and the ones that mirror another display.
func (m Model) hiddenOutputSegments(outputs []editableOutput, selected int, width int) []canvasSegment {
	off := make([]int, 0, len(outputs))
	mirrored := make([]int, 0, len(outputs))
	for idx, output := range outputs {
		switch {
		case !output.Enabled:
			off = append(off, idx)
		case output.MirrorOf != "":
			mirrored = append(mirrored, idx)
		}
	}
	if len(off) == 0 && len(mirrored) == 0 {
		return nil
	}

	p := m.styles.palette
	segments := make([]canvasSegment, 0, len(off)+len(mirrored)+4)
	first := true
	add := func(label string, indexes []int, name func(editableOutput) string) {
		if len(indexes) == 0 {
			return
		}
		if !first {
			segments = append(segments, canvasSegment{text: "   ", fg: p.cardMuted})
		}
		first = false
		segments = append(segments, canvasSegment{text: label, fg: p.cardMuted})
		for pos, idx := range indexes {
			if pos > 0 {
				segments = append(segments, canvasSegment{text: ", ", fg: p.cardMuted})
			}
			fg, bold := p.cardDisabledFg, false
			if idx == selected {
				fg, bold = p.cardSelectedBorder, true
			}
			segments = append(segments, canvasSegment{text: name(outputs[idx]), fg: fg, bold: bold})
		}
	}

	segments = append(segments, canvasSegment{text: " ", fg: p.cardMuted})
	add("Off: ", off, func(o editableOutput) string { return o.Name })
	add("Mirrored: ", mirrored, func(o editableOutput) string {
		return o.Name + " → " + outputNameForKeyIn(outputs, o.MirrorOf)
	})
	segments = append(segments, canvasSegment{text: " ", fg: p.cardMuted})

	used := 0
	for idx, segment := range segments {
		remaining := width - used
		if remaining <= 0 {
			return segments[:idx]
		}
		if lipgloss.Width(segment.text) > remaining {
			segments[idx].text = fitString(segment.text, remaining)
			return segments[:idx+1]
		}
		used += lipgloss.Width(segment.text)
	}
	return segments
}

func paintSnapMark(grid [][]canvasCell, rect canvasRect, edge snapEdge, highlight string) {
	if len(grid) == 0 || len(grid[0]) == 0 {
		return
	}

	x1 := clampInt(rect.x, 0, len(grid[0])-1)
	y1 := clampInt(rect.y, 0, len(grid)-1)
	x2 := clampInt(rect.x+rect.w-1, 0, len(grid[0])-1)
	y2 := clampInt(rect.y+rect.h-1, 0, len(grid)-1)
	switch edge {
	case snapEdgeLeft:
		for y := y1; y <= y2; y++ {
			grid[y][x1] = canvasCell{ch: '┃', fg: highlight, bg: grid[y][x1].bg, bold: true}
		}
	case snapEdgeRight:
		for y := y1; y <= y2; y++ {
			grid[y][x2] = canvasCell{ch: '┃', fg: highlight, bg: grid[y][x2].bg, bold: true}
		}
	case snapEdgeTop:
		for x := x1; x <= x2; x++ {
			grid[y1][x] = canvasCell{ch: '━', fg: highlight, bg: grid[y1][x].bg, bold: true}
		}
	case snapEdgeBottom:
		for x := x1; x <= x2; x++ {
			grid[y2][x] = canvasCell{ch: '━', fg: highlight, bg: grid[y2][x].bg, bold: true}
		}
	}
}

func renderCanvasCells(grid [][]canvasCell) string {
	lines := make([]string, len(grid))
	for y, row := range grid {
		var line strings.Builder
		var run strings.Builder
		cur := canvasCell{}
		have := false
		flush := func() {
			if !have || run.Len() == 0 {
				return
			}
			style := lipgloss.NewStyle()
			if cur.fg != "" {
				style = style.Foreground(lipgloss.Color(cur.fg))
			}
			if cur.bg != "" {
				style = style.Background(lipgloss.Color(cur.bg))
			}
			if cur.bold {
				style = style.Bold(true)
			}
			line.WriteString(style.Render(run.String()))
			run.Reset()
		}
		for _, cell := range row {
			if !have || cell.fg != cur.fg || cell.bg != cur.bg || cell.bold != cur.bold {
				flush()
				cur = cell
				have = true
			}
			run.WriteRune(cell.ch)
		}
		flush()
		lines[y] = line.String()
	}
	return strings.Join(lines, "\n")
}

func normalizeModes(modes []string, current string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(modes)+1)
	add := func(mode string) {
		mode = strings.TrimSpace(mode)
		if mode == "" || seen[mode] {
			return
		}
		seen[mode] = true
		out = append(out, mode)
	}

	add(current)
	for _, mode := range modes {
		add(mode)
	}
	return out
}

func indexOf(values []string, target string) int {
	target = strings.TrimSpace(target)
	for idx, value := range values {
		if strings.TrimSpace(value) == target {
			return idx
		}
	}
	return -1
}

func fitString(value string, width int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= width {
		return value
	}
	if width <= 3 {
		return string(runes[:width])
	}
	return string(runes[:width-3]) + "..."
}

func blankFallback(value string, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func defaultProfileName() string {
	return "profile-" + time.Now().Format("20060102-150405")
}

func (m *Model) showSnapHint(hint *snapHintState) tea.Cmd {
	if hint == nil {
		m.snap = nil
		return nil
	}
	m.snapSeq++
	hint.Token = m.snapSeq
	m.snap = hint
	return clearSnapCmd(hint.Token)
}

func clearSnapCmd(token int) tea.Cmd {
	return tea.Tick(700*time.Millisecond, func(time.Time) tea.Msg {
		return clearSnapMsg{token: token}
	})
}

func clearToastCmd(token int) tea.Cmd {
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg {
		return clearToastMsg{token: token}
	})
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func targetLabel(name string) string {
	if strings.TrimSpace(name) == "" || name == "draft" {
		return "Draft changes"
	}
	return fmt.Sprintf("Profile %q", name)
}

func boolText(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func vrrLabel(v int) string {
	switch v {
	case -1:
		return "global"
	case 1:
		return "on"
	case 2:
		return "fullscreen"
	case 3:
		return "games"
	default:
		return "off"
	}
}

func triStateLabel(v int) string {
	switch v {
	case -1:
		return "off"
	case 1:
		return "on"
	default:
		return "auto"
	}
}

func transformLabel(v int) string {
	switch v {
	case 0:
		return "normal"
	case 1:
		return "90"
	case 2:
		return "180"
	case 3:
		return "270"
	case 4:
		return "flip"
	case 5:
		return "flip-90"
	case 6:
		return "flip-180"
	case 7:
		return "flip-270"
	default:
		return fmt.Sprintf("%d", v)
	}
}

func blankStrategy(strategy profile.WorkspaceStrategy) profile.WorkspaceStrategy {
	if strategy == "" {
		return profile.DefaultWorkspaceStrategy()
	}
	return strategy
}

func wrapIndex(idx, length int) int {
	if length <= 0 {
		return 0
	}
	for idx < 0 {
		idx += length
	}
	return idx % length
}

func wrapValue(value, minValue, maxValue int) int {
	if maxValue < minValue {
		return minValue
	}
	rangeSize := maxValue - minValue + 1
	for value < minValue {
		value += rangeSize
	}
	for value > maxValue {
		value -= rangeSize
	}
	return value
}

func clampIndex(idx, length int) int {
	if length <= 0 {
		return 0
	}
	if idx < 0 {
		return length - 1
	}
	if idx >= length {
		return 0
	}
	return idx
}

func layoutMoveDelta(key string) (dx, dy int, ok bool) {
	switch key {
	case "left", "h":
		return -100, 0, true
	case "right", "l":
		return 100, 0, true
	case "up", "k":
		return 0, -100, true
	case "down", "j":
		return 0, 100, true
	case "shift+left":
		return -10, 0, true
	case "shift+right":
		return 10, 0, true
	case "shift+up":
		return 0, -10, true
	case "shift+down":
		return 0, 10, true
	case "ctrl+left":
		return -1, 0, true
	case "ctrl+right":
		return 1, 0, true
	case "ctrl+up":
		return 0, -1, true
	case "ctrl+down":
		return 0, 1, true
	case "H":
		return -500, 0, true
	case "L":
		return 500, 0, true
	case "K":
		return 0, -500, true
	case "J":
		return 0, 500, true
	default:
		return 0, 0, false
	}
}

func layoutSnapDirection(key string) (snapDirection, bool) {
	switch key {
	case "alt+left":
		return snapDirectionLeft, true
	case "alt+right":
		return snapDirectionRight, true
	case "alt+up":
		return snapDirectionUp, true
	case "alt+down":
		return snapDirectionDown, true
	default:
		return snapDirectionLeft, false
	}
}

func clampFloat(value, minValue, maxValue float64) float64 {
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func clampInt(value, minValue, maxValue int) int {
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func adjustPositiveInt(value, delta int) int {
	maxInt := int(^uint(0) >> 1)
	if delta > 0 && value > maxInt-delta {
		return maxInt
	}
	if delta < 0 && value < 1-delta {
		return 1
	}
	return max(1, value+delta)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func focusedOutputIndex(outputs []editableOutput) int {
	for idx, output := range outputs {
		if output.Focused {
			return idx
		}
	}
	return -1
}

func outputIndexByKey(outputs []editableOutput, key string) int {
	for idx, output := range outputs {
		if output.Key == key {
			return idx
		}
	}
	return 0
}

var layoutFields = []string{
	"Enabled",
	"Resolution",
	"Scale",
	"Color depth (bpc)",
	"Color space / EOTF",
	"VRR",
	"Rotation",
	"Position X",
	"Position Y",
	"Mirror",
	"SDR luminance scale",
	"SDR saturation scale",
	"SDR black level (cd/m²)",
	"SDR white level (cd/m²)",
	"SDR EOTF",
	"Display black (cd/m²)",
	"Display peak (cd/m²)",
	"Max frame-average (cd/m²)",
	"WCG capability",
	"HDR capability",
	"ICC device profile",
	// Refresh is field 21 so the other field numbers stay put; the Display
	// tab lists it right after Resolution.
	"Refresh",
}

const advancedFieldStart = 10

func layoutFieldShortLabel(field int) string {
	switch field {
	case 0:
		// "On" would read as a value beside the On/Off choice row.
		return "Enabled"
	case 3:
		return "Depth (bpc)"
	case 4:
		return "Space/EOTF"
	case 10:
		return "SDR lum. x"
	case 11:
		return "SDR sat. x"
	case 12:
		return "SDR black"
	case 13:
		return "SDR white"
	case 15:
		return "Disp. black"
	case 16:
		return "Disp. peak"
	case 17:
		return "Frame avg."
	case 18:
		return "WCG cap."
	case 19:
		return "HDR cap."
	case 20:
		return "ICC profile"
	case 6:
		return "Rot"
	case 7:
		return "X"
	case 8:
		return "Y"
	case 9:
		return "Mirror"
	default:
		return layoutFields[field]
	}
}

var workspaceFields = []string{
	"Strategy",
	"Max workspaces",
	"Group size",
	"Persistence",
}

func (m Model) isOutputOverlapping(o editableOutput) bool {
	if !o.Enabled || o.MirrorOf != "" {
		return false
	}
	w1, h1 := o.logicalSize()
	x1_1, y1_1 := o.X, o.Y
	x2_1, y2_1 := o.X+w1, o.Y+h1

	for _, other := range m.editOutputs {
		if other.Name == o.Name || !other.Enabled || other.MirrorOf != "" {
			continue
		}

		w2, h2 := other.logicalSize()
		x1_2, y1_2 := other.X, other.Y
		x2_2, y2_2 := other.X+w2, other.Y+h2

		if x1_1 < x2_2 && x2_1 > x1_2 &&
			y1_1 < y2_2 && y2_1 > y1_2 {
			return true
		}
	}
	return false
}
