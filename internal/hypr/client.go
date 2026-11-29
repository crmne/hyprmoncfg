package hypr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type EventType string

const (
	EventMonitorAdded   EventType = "monitoradded"
	EventMonitorRemoved EventType = "monitorremoved"
	// EventWorkspace reports that a monitor may now show another workspace:
	// a workspace switch, a focus change between monitors, or a workspace
	// moved to another monitor.
	EventWorkspace EventType = "workspace"
)

type Event struct {
	Type  EventType
	Value string
	Raw   string
}

type VersionInfo struct {
	Version string `json:"version"`
	Tag     string `json:"tag"`
}

type instanceInfo struct {
	Instance string `json:"instance"`
	WLSocket string `json:"wl_socket"`
}

type Client struct {
	hyprctl string
	// Tests can supply an isolated probe; production clients share one gate.
	connectorEnricher *monitorConnectorEnricher
}

func NewClient() (*Client, error) {
	path, err := exec.LookPath("hyprctl")
	if err != nil {
		return nil, fmt.Errorf("hyprctl not found in PATH")
	}
	return &Client{hyprctl: path}, nil
}

func (c *Client) Monitors(ctx context.Context) ([]Monitor, error) {
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	cmd, err := c.commandContext(ctx, "-j", "monitors", "all")
	if err != nil {
		return nil, err
	}
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to query monitors: %w", err)
	}
	var monitors []Monitor
	if err := json.Unmarshal(out, &monitors); err != nil {
		return nil, fmt.Errorf("failed to decode hyprctl monitors JSON: %w", err)
	}
	monitors = dropSyntheticMonitors(monitors)
	normalizeMirrorTargets(monitors)
	enricher := c.connectorEnricher
	if enricher == nil {
		enricher = sharedMonitorConnectorEnricher
	}
	return enricher.enrich(ctx, monitors)
}

// XWaylandForcedZeroScaling reports Hyprland's xwayland:force_zero_scaling
// option. With it on, XWayland gives X11 clients a 1x screen and each app
// scales itself, which is what Omarchy pins GDK_SCALE for. With it off,
// XWayland hands them the monitor's own resolution and the compositor does the
// scaling, so a global GDK_SCALE is applied a second time and those apps come
// up magnified.
//
// The second result is false when Hyprland does not answer, so callers keep
// their previous behaviour rather than failing an apply over a preference.
func (c *Client) XWaylandForcedZeroScaling(ctx context.Context) (bool, bool) {
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	cmd, err := c.commandContext(ctx, "getoption", "xwayland:force_zero_scaling")
	if err != nil {
		return false, false
	}
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return false, false
	}
	return optionBool(out)
}

// optionBool reads the value out of hyprctl getoption, which prints lines such
// as "bool: false" and "set: true" for a value Hyprland has not overridden.
func optionBool(out []byte) (bool, bool) {
	for _, line := range strings.Split(string(out), "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if !found || !strings.EqualFold(strings.TrimSpace(key), "bool") {
			continue
		}
		parsed, err := strconv.ParseBool(strings.TrimSpace(value))
		if err != nil {
			return false, false
		}
		return parsed, true
	}
	return false, false
}

// fallbackConnectorName is what Hyprland calls the placeholder head it invents
// when no real output is driving anything, so the compositor has somewhere to
// draw rather than falling over.
const fallbackConnectorName = "FALLBACK"

// dropSyntheticMonitors removes heads that exist only inside Hyprland. The
// placeholder appears exactly when every real output is off and reports itself
// as enabled, which is the one moment it does the most damage: it makes "is
// everything disabled?" answer no, so the guard that would switch a display
// back on stands down and leaves a black screen with no way back.
//
// Filtering here rather than at that guard keeps the rest of the program honest
// too. A head with no connector and no hardware behind it would otherwise be
// hashed into the monitor set, matched against saved profiles, drawn by the
// panel, and captured into a profile saved from live state.
func dropSyntheticMonitors(monitors []Monitor) []Monitor {
	filtered := monitors[:0]
	for _, monitor := range monitors {
		if strings.EqualFold(strings.TrimSpace(monitor.Name), fallbackConnectorName) {
			continue
		}
		filtered = append(filtered, monitor)
	}
	return filtered
}

// normalizeMirrorTargets rewrites what hyprctl reports for a mirroring monitor
// into the connector name every other code path keys on. Hyprland says "none"
// when nothing is mirrored and otherwise names the source by monitor ID, which
// matches no connector and would silently drop the mirror when a profile is
// saved from live state.
func normalizeMirrorTargets(monitors []Monitor) {
	nameByID := make(map[string]string, len(monitors))
	for _, monitor := range monitors {
		nameByID[strconv.Itoa(monitor.ID)] = monitor.Name
	}

	for i := range monitors {
		target := strings.TrimSpace(monitors[i].MirrorOf)
		if target == "" || target == "none" {
			monitors[i].MirrorOf = ""
			continue
		}
		if name, ok := nameByID[target]; ok {
			monitors[i].MirrorOf = name
			continue
		}
		monitors[i].MirrorOf = target
	}
}

// CursorPosition reports the pointer position in global layout coordinates.
func (c *Client) CursorPosition(ctx context.Context) (x, y int, err error) {
	cmd, err := c.commandContext(ctx, "-j", "cursorpos")
	if err != nil {
		return 0, 0, err
	}
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, fmt.Errorf("failed to query the cursor position: %w", err)
	}
	var pos struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	if err := json.Unmarshal(out, &pos); err != nil {
		return 0, 0, fmt.Errorf("failed to decode hyprctl cursorpos JSON: %w", err)
	}
	return int(pos.X), int(pos.Y), nil
}

func (c *Client) Workspaces(ctx context.Context) ([]WorkspaceState, error) {
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	cmd, err := c.commandContext(ctx, "-j", "workspaces")
	if err != nil {
		return nil, err
	}
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to query workspaces: %w", err)
	}
	var workspaces []WorkspaceState
	if err := json.Unmarshal(out, &workspaces); err != nil {
		return nil, fmt.Errorf("failed to decode hyprctl workspaces JSON: %w", err)
	}
	return workspaces, nil
}

func (c *Client) WorkspaceRules(ctx context.Context) ([]WorkspaceRule, error) {
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	cmd, err := c.commandContext(ctx, "-j", "workspacerules")
	if err != nil {
		return nil, err
	}
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to query workspace rules: %w", err)
	}
	var rules []WorkspaceRule
	if err := json.Unmarshal(out, &rules); err != nil {
		return nil, fmt.Errorf("failed to decode hyprctl workspace rules JSON: %w", err)
	}
	return rules, nil
}

func (c *Client) Version(ctx context.Context) (VersionInfo, error) {
	cmd, err := c.commandContext(ctx, "-j", "version")
	if err != nil {
		return VersionInfo{}, err
	}
	out, err := cmd.Output()
	if err != nil {
		return VersionInfo{}, fmt.Errorf("failed to query hyprctl version: %w", err)
	}
	var version VersionInfo
	if err := json.Unmarshal(out, &version); err != nil {
		return VersionInfo{}, fmt.Errorf("failed to decode hyprctl version JSON: %w", err)
	}
	return version, nil
}

func (c *Client) SupportsMonitorV2(ctx context.Context) (bool, error) {
	version, err := c.Version(ctx)
	if err != nil {
		return false, err
	}
	return versionAtLeast(firstNonEmpty(version.Version, version.Tag), 0, 50, 0), nil
}

func (c *Client) Reload(ctx context.Context) error {
	cmd, err := c.commandContext(ctx, "reload")
	if err != nil {
		return err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to reload Hyprland: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Eval executes Lua in the active Hyprland config state and returns Hyprland's
// response. Hyprland 0.55 supports eval for Lua configs and replies with "ok"
// when the expression completes successfully.
func (c *Client) Eval(ctx context.Context, code string) (string, error) {
	cmd, err := c.commandContext(ctx, "eval", code)
	if err != nil {
		return "", err
	}
	out, err := cmd.CombinedOutput()
	response := strings.TrimSpace(string(out))
	if err != nil {
		return response, fmt.Errorf("failed evaluating Hyprland Lua: %w (%s)", err, response)
	}
	return response, nil
}

func (c *Client) KeywordMonitor(ctx context.Context, value string) error {
	cmd, err := c.commandContext(ctx, "keyword", "monitor", value)
	if err != nil {
		return err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed applying monitor keyword %q: %w (%s)", value, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (c *Client) KeywordWorkspace(ctx context.Context, value string) error {
	cmd, err := c.commandContext(ctx, "keyword", "workspace", value)
	if err != nil {
		return err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed applying workspace keyword %q: %w (%s)", value, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (c *Client) Dispatch(ctx context.Context, dispatcher string, args ...string) error {
	allArgs := append([]string{"dispatch", dispatcher}, args...)
	cmd, err := c.commandContext(ctx, allArgs...)
	if err != nil {
		return err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed dispatch %q: %w (%s)", dispatcher, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// WakeDisplays turns DPMS on for every output. Hyprland running a Lua config
// only accepts the Lua dispatcher form, and a legacy config only the classic
// one, so the caller has to say which config is loaded.
func (c *Client) WakeDisplays(ctx context.Context, luaDispatch bool) error {
	if luaDispatch {
		return c.Dispatch(ctx, `hl.dsp.dpms({ action = "enable" })`)
	}
	return c.Dispatch(ctx, "dpms", "on")
}

// SleepDisplay turns DPMS off for one output, in the dispatcher form of the
// loaded config like WakeDisplays.
func (c *Client) SleepDisplay(ctx context.Context, name string, luaDispatch bool) error {
	if luaDispatch {
		return c.Dispatch(ctx, fmt.Sprintf("hl.dsp.dpms({ action = %q, monitor = %q })", "disable", name))
	}
	return c.Dispatch(ctx, "dpms", "off", name)
}

// LuaDispatchRejected reports whether a classic dispatch failed because
// Hyprland reads a Lua config. Hyprland 0.56 wraps `hyprctl dispatch X` as
// `hl.dispatch(X)`, which a classic dispatcher with arguments does not parse,
// and adds a note pointing at the Lua syntax. Hyprland before 0.55 never says
// either, so this cannot misfire there.
func LuaDispatchRejected(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "dispatch in lua is a shorthand") ||
		strings.Contains(message, "return hl.dispatch(")
}

func (c *Client) BatchKeywordMonitor(ctx context.Context, values []string) error {
	if len(values) == 0 {
		return nil
	}
	commands := make([]string, 0, len(values))
	for _, v := range values {
		commands = append(commands, "keyword monitor "+v)
	}
	return c.Batch(ctx, commands)
}

func (c *Client) BatchKeywordWorkspace(ctx context.Context, values []string) error {
	if len(values) == 0 {
		return nil
	}
	commands := make([]string, 0, len(values))
	for _, v := range values {
		commands = append(commands, "keyword workspace "+v)
	}
	return c.Batch(ctx, commands)
}

// BatchSafe reports whether command can travel inside one hyprctl --batch
// argument. hyprctl splits that argument on every ";", so a value carrying one
// (such as an EDID-controlled monitor description) would end the command and
// run whatever follows it as another hyprctl command.
func BatchSafe(command string) bool {
	return !strings.ContainsAny(command, ";\r\n\x00")
}

func (c *Client) Batch(ctx context.Context, commands []string) error {
	if len(commands) == 0 {
		return nil
	}
	for _, command := range commands {
		if !BatchSafe(command) {
			return fmt.Errorf("refusing unsafe hyprctl batch command %q", command)
		}
	}
	cmd, err := c.commandContext(ctx, "--batch", strings.Join(commands, " ; "))
	if err != nil {
		return err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed hyprctl batch apply: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (c *Client) commandContext(ctx context.Context, args ...string) (*exec.Cmd, error) {
	instance, err := c.InstanceSignature(ctx)
	if err != nil {
		return nil, err
	}
	cmdArgs := append([]string{"--instance", instance}, args...)
	cmd := exec.CommandContext(ctx, c.hyprctl, cmdArgs...)
	// Bound a canceled helper whose descendant inherited its output pipe.
	cmd.WaitDelay = 100 * time.Millisecond
	return cmd, nil
}

// InstanceSignature identifies the same compositor for queries and profile hooks.
func (c *Client) InstanceSignature(ctx context.Context) (string, error) {
	if sig := strings.TrimSpace(os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")); sig != "" {
		return sig, nil
	}
	return c.discoverInstance(ctx)
}

func (c *Client) discoverInstance(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, c.hyprctl, "-j", "instances")
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	var instances []instanceInfo
	if err == nil {
		err = json.Unmarshal(out, &instances)
	}
	if err != nil || len(instances) == 0 {
		// Some hyprctl builds emit a bare ']' for an empty instance list.
		// Read the same lock files directly and require a live command socket.
		// Never repair malformed JSON by guessing which session it meant.
		instances, err = runningInstances(ctx)
		if err != nil {
			return "", err
		}
	}
	return selectInstance(instances, strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")))
}

func runningInstances(ctx context.Context) ([]instanceInfo, error) {
	runtimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR"))
	if runtimeDir == "" {
		return nil, errors.New("XDG_RUNTIME_DIR is not set; cannot discover Hyprland instances")
	}
	dir := filepath.Join(runtimeDir, "hypr")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Hyprland instances: %w", err)
	}
	var instances []instanceInfo
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		lock, err := os.ReadFile(filepath.Join(path, "hyprland.lock"))
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimSpace(string(lock)), "\n")
		if len(lines) != 2 {
			continue
		}
		pid, err := strconv.Atoi(lines[0])
		if err != nil || pid <= 0 || strings.TrimSpace(lines[1]) == "" {
			continue
		}
		dialer := net.Dialer{Timeout: 250 * time.Millisecond}
		conn, err := dialer.DialContext(ctx, "unix", filepath.Join(path, ".socket.sock"))
		if err != nil {
			continue
		}
		_ = conn.Close()
		instances = append(instances, instanceInfo{Instance: entry.Name(), WLSocket: strings.TrimSpace(lines[1])})
	}
	return instances, nil
}

func selectInstance(instances []instanceInfo, waylandDisplay string) (string, error) {
	if len(instances) == 0 {
		return "", errors.New("no running Hyprland instances found")
	}
	if waylandDisplay != "" {
		matches := make([]instanceInfo, 0, len(instances))
		for _, inst := range instances {
			if inst.WLSocket == waylandDisplay {
				matches = append(matches, inst)
			}
		}
		if len(matches) == 1 {
			return matches[0].Instance, nil
		}
		if len(matches) > 1 {
			return "", fmt.Errorf("multiple Hyprland instances match WAYLAND_DISPLAY=%q", waylandDisplay)
		}
		return "", fmt.Errorf("no Hyprland instance matches WAYLAND_DISPLAY=%q", waylandDisplay)
	}
	if len(instances) == 1 {
		return instances[0].Instance, nil
	}
	return "", errors.New("multiple Hyprland instances found; set HYPRLAND_INSTANCE_SIGNATURE or WAYLAND_DISPLAY")
}

func (c *Client) socket2Path(ctx context.Context) (string, error) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	sig, err := c.InstanceSignature(ctx)
	if err != nil {
		return "", err
	}
	return filepath.Join(runtimeDir, "hypr", sig, ".socket2.sock"), nil
}

func (c *Client) SubscribeMonitorEvents(ctx context.Context) (<-chan Event, <-chan error) {
	events := make(chan Event)
	errorsCh := make(chan error, 1)

	go func() {
		defer close(events)
		defer close(errorsCh)

		socketPath, err := c.socket2Path(ctx)
		if err != nil {
			if ctx.Err() == nil {
				errorsCh <- err
			}
			return
		}

		dialer := net.Dialer{Timeout: 5 * time.Second}
		conn, err := dialer.DialContext(ctx, "unix", socketPath)
		if err != nil {
			if ctx.Err() == nil {
				errorsCh <- fmt.Errorf("failed to connect to hyprland socket2: %w", err)
			}
			return
		}
		defer conn.Close()
		stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stopClose()

		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			event, ok := parseEvent(line)
			if !ok {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case events <- event:
			}
		}

		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			errorsCh <- err
		}
	}()

	return events, errorsCh
}

func parseEvent(line string) (Event, bool) {
	parts := strings.SplitN(line, ">>", 2)
	if len(parts) != 2 {
		return Event{}, false
	}
	typeName := strings.TrimSpace(parts[0])
	value := strings.TrimSpace(parts[1])

	switch {
	case strings.HasPrefix(typeName, string(EventMonitorAdded)):
		return Event{Type: EventMonitorAdded, Value: value, Raw: line}, true
	case strings.HasPrefix(typeName, string(EventMonitorRemoved)):
		return Event{Type: EventMonitorRemoved, Value: value, Raw: line}, true
	case typeName == "workspacev2" || typeName == "focusedmonv2" || typeName == "moveworkspacev2":
		return Event{Type: EventWorkspace, Value: value, Raw: line}, true
	}
	return Event{}, false
}

func versionAtLeast(value string, wantMajor, wantMinor, wantPatch int) bool {
	parts := strings.Split(strings.TrimSpace(strings.TrimPrefix(value, "v")), ".")
	if len(parts) == 0 {
		return false
	}
	parsed := []int{0, 0, 0}
	for idx := 0; idx < len(parsed) && idx < len(parts); idx++ {
		part := parts[idx]
		end := 0
		for end < len(part) && part[end] >= '0' && part[end] <= '9' {
			end++
		}
		if end == 0 {
			continue
		}
		n, err := strconv.Atoi(part[:end])
		if err != nil {
			continue
		}
		parsed[idx] = n
	}

	if parsed[0] != wantMajor {
		return parsed[0] > wantMajor
	}
	if parsed[1] != wantMinor {
		return parsed[1] > wantMinor
	}
	return parsed[2] >= wantPatch
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
