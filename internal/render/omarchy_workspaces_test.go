package render

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmne/hyprmoncfg/internal/config"
	"github.com/crmne/hyprmoncfg/internal/hypr"
	"github.com/crmne/hyprmoncfg/internal/profile"
)

func TestOmarchyWorkspaceOwnershipFollowsPlanner(t *testing.T) {
	monitors := []hypr.Monitor{{Name: "DP-1", Description: "Test display", Width: 1920, Height: 1080, RefreshRate: 60, Scale: 1}}
	p := profile.FromMonitors("Desk", monitors)
	for _, enabled := range []bool{true, false} {
		p.Workspaces.Enabled = enabled
		for _, format := range []config.HyprConfigFormat{config.HyprConfigLua, config.HyprConfigLegacy} {
			got, err := RenderConfig(p, monitors, Options{Format: format, UseMonitorV2: true})
			if err != nil {
				t.Fatal(err)
			}
			want := enabled && format == config.HyprConfigLua
			if strings.Contains(got, "o.workspaces.reconcile = function() end") != want {
				t.Fatalf("ownership block: enabled=%v format=%v\n%s", enabled, format, got)
			}
		}
	}
}

// A plan that places no numbered workspace leaves Omarchy's per-monitor
// workspaces and shortcuts alone (#113).
func TestOmarchyWorkspaceTakeoverNeedsANumberedWorkspace(t *testing.T) {
	monitors := []hypr.Monitor{{Name: "DP-1", Description: "Test display", Width: 1920, Height: 1080, RefreshRate: 60, Scale: 1}}
	p := profile.FromMonitors("Desk", monitors)
	key := p.Outputs[0].Key
	for _, tc := range []struct {
		name  string
		rules []profile.WorkspaceRule
		want  bool
	}{
		{"no rules", nil, false},
		{"only a special workspace", []profile.WorkspaceRule{{Workspace: "special:qconsole"}}, false},
		{"only a named workspace", []profile.WorkspaceRule{{Workspace: "name:chat", OutputKey: key}}, false},
		{"a numbered workspace", []profile.WorkspaceRule{{Workspace: "special:qconsole"}, {Workspace: "3", OutputKey: key}}, true},
	} {
		p.Workspaces = profile.WorkspaceSettings{Enabled: true, Strategy: profile.WorkspaceStrategyManual, Rules: tc.rules}
		got, err := RenderConfig(p, monitors, Options{Format: config.HyprConfigLua, UseMonitorV2: true})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "o.workspaces.reconcile = function() end") != tc.want {
			t.Fatalf("%s: takeover=%v, want %v\n%s", tc.name, !tc.want, tc.want, got)
		}
	}
}

func TestOmarchyMonitorPanelHandoffIsLuaOnly(t *testing.T) {
	monitors := []hypr.Monitor{{Name: "DP-1", Description: "Test display", Width: 1920, Height: 1080, RefreshRate: 60, Scale: 1}}
	p := profile.FromMonitors("Desk", monitors)
	for _, enabled := range []bool{true, false} {
		p.Workspaces.Enabled = enabled
		for _, format := range []config.HyprConfigFormat{config.HyprConfigLua, config.HyprConfigLegacy} {
			got, err := RenderConfig(p, monitors, Options{Format: format, UseMonitorV2: true})
			if err != nil {
				t.Fatal(err)
			}
			want := format == config.HyprConfigLua
			if strings.Contains(got, "omarchy_monitor_panel_settings = false") != want {
				t.Fatalf("panel handoff: planner=%v format=%v\n%s", enabled, format, got)
			}
		}
	}
}

func TestOmarchyGDKScaleFollowsLowestActiveScale(t *testing.T) {
	cases := []struct {
		name string
		outs []matchedOutput
		want string
	}{
		{"rounds", []matchedOutput{{config: profile.OutputConfig{Enabled: true, Scale: 1.6}}}, `hl.env("GDK_SCALE", "2")`},
		{"lowest wins", []matchedOutput{{config: profile.OutputConfig{Enabled: true, Scale: 2}}, {config: profile.OutputConfig{Enabled: true, Scale: 1.25}}}, `hl.env("GDK_SCALE", "1")`},
		{"skips off and mirrored", []matchedOutput{
			{config: profile.OutputConfig{Enabled: false, Scale: 1}},
			{config: profile.OutputConfig{Enabled: true, Scale: 1, MirrorOf: "a"}},
			{config: profile.OutputConfig{Enabled: true, Scale: 2}},
		}, `hl.env("GDK_SCALE", "2")`},
	}
	for _, tc := range cases {
		if got := omarchyGDKScaleSection(tc.outs, false); !strings.Contains(got, tc.want) {
			t.Fatalf("%s: got %q", tc.name, got)
		}
	}
	if got := omarchyGDKScaleSection(nil, false); got != "" {
		t.Fatalf("no outputs: %q", got)
	}
	if got := omarchyGDKScaleSection(cases[0].outs, true); got != "" {
		t.Fatalf("XWayland scales X11 clients itself, GDK_SCALE must stay untouched: %q", got)
	}
}

func TestOmarchyGDKScaleYieldsToXWaylandScaling(t *testing.T) {
	monitors := []hypr.Monitor{{Name: "eDP-1", Description: "Laptop panel", Width: 2880, Height: 1920, RefreshRate: 120, Scale: 2}}
	p := profile.FromMonitors("Laptop", monitors)
	for _, xwaylandScalesX11 := range []bool{false, true} {
		got, err := RenderConfig(p, monitors, Options{Format: config.HyprConfigLua, UseMonitorV2: true, XWaylandScalesX11: xwaylandScalesX11})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, `hl.env("GDK_SCALE"`) == xwaylandScalesX11 {
			t.Fatalf("xwaylandScalesX11=%v\n%s", xwaylandScalesX11, got)
		}
	}
}

// A profile switch after login must reach apps started through systemd or
// D-Bus activation, which keep the GDK_SCALE uwsm exported at login (#124).
func TestOmarchyGDKScaleReachesTheSessionEnvironment(t *testing.T) {
	lua, err := exec.LookPath("lua")
	if err != nil {
		t.Skip("Lua interpreter is required for the generated-config runtime check")
	}
	section := omarchyGDKScaleSection([]matchedOutput{{config: profile.OutputConfig{Enabled: true, Scale: 1}}}, false)
	path := filepath.Join(t.TempDir(), "gdk.lua")
	script := `
local env, commands = {}, {}
hl = { env = function(k, v) env[k] = v end, exec_cmd = function(cmd) commands[#commands + 1] = cmd end }
o = {}
` + section + `
assert(env.GDK_SCALE == "1", "Hyprland environment not set")
assert(#commands == 1 and commands[1] == "dbus-update-activation-environment --systemd GDK_SCALE=1", "session environment not updated: " .. tostring(commands[1]))
-- Plain Hyprland without Omarchy leaves both alone.
env, commands, o = {}, {}, nil
` + section + `
assert(env.GDK_SCALE == nil and #commands == 0)
`
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(lua, path).CombinedOutput(); err != nil {
		t.Fatalf("generated GDK_SCALE section failed: %v\n%s", err, output)
	}
}

func TestOmarchyWorkspaceHandoffRuntime(t *testing.T) {
	lua, err := exec.LookPath("lua")
	if err != nil {
		t.Skip("Lua interpreter is required for the generated-config runtime check")
	}
	path := filepath.Join(t.TempDir(), "handoff.lua")
	script := `
local bindings, events, calls = {}, {}, {}
local original = { enabled = true, reconcile = function() error("Omarchy reassigned global workspaces") end }
o = { workspaces = original, bind_expressions = {}, rebind = function(key, _, fn) bindings[key] = fn end }
for _, event in ipairs({"start", "reload", "plug", "unplug"}) do
  events[event] = function() original.reconcile() end
end
local function dispatch(kind)
  return function(spec) return function() calls[#calls + 1] = { kind = kind, spec = spec } end end
end
local monitors = { u = { name = "DP-2" } }
local active, rules = { id = 6 }, {}
hl = { get_monitor = function(selector) return monitors[selector] end, get_active_workspace = function() return active end,
  workspace_rule = function(spec) rules[#rules + 1] = { spec = spec, before = #calls } end,
  dispatch = function(fn) fn() end, dsp = { focus = dispatch("focus"), window = { move = dispatch("window") }, workspace = { move = dispatch("workspace") } } }
` + omarchyGlobalWorkspacesSection([]profile.WorkspaceRule{{Workspace: "1", Persistent: true, Default: true}, {Workspace: "6", Persistent: true, Default: true}, {Workspace: "7"}}) + `
assert(o.workspaces == original and original.enabled == false)
for _, fn in pairs(events) do fn() end
local function run(key, kind, workspace, follow)
  assert(bindings[key], key)
  assert(o.bind_expressions[bindings[key]], "keybindings menu lost its action")
  bindings[key]()
  local call = calls[#calls]
  assert(call.kind == kind and call.spec.workspace == workspace, key .. " resolved incorrectly")
  assert(call.spec.monitor == nil, "a number shortcut must follow the global workspace rule")
  if follow ~= nil then assert(call.spec.follow == follow) end
end
run("SUPER + code:11", "focus", "2")
run("SUPER + SHIFT + code:13", "window", "4", true)
run("SUPER + SHIFT + ALT + code:15", "window", "6", false)
run("SUPER + TAB", "focus", "e+1")
run("SUPER + SHIFT + TAB", "focus", "e-1")
run("SUPER + CTRL + TAB", "focus", "previous")
bindings["SUPER + SHIFT + ALT + UP"]()
assert(calls[#calls].kind == "workspace" and calls[#calls].spec.monitor == "DP-2", "workspace.move needs the monitor, not the direction")
-- A persistent planned workspace, here a monitor's default, is pinned to its
-- new monitor before it moves, so Hyprland does not move it back (#123).
assert(#rules == 1, "the persistent workspace was not pinned to its new monitor")
local pin = rules[1]
assert(pin.spec.workspace == "6" and pin.spec.monitor == "DP-2" and pin.spec.persistent == true and pin.spec.default == false, "wrong runtime rule")
assert(pin.before == #calls - 1, "the rule must come before the move")
-- A workspace the plan does not make persistent just moves.
active = { id = 7 }
bindings["SUPER + SHIFT + ALT + UP"]()
assert(#rules == 1 and calls[#calls].kind == "workspace", "a non-persistent workspace got a rule")
-- No monitor that way: nothing to move, and no error on screen.
bindings["SUPER + SHIFT + ALT + DOWN"]()
assert(#calls == 8, "unexpected monitor reassignment or workspace renumbering")
-- The same generated file must remain portable to plain Hyprland and older Omarchy.
o, hl = nil, nil
` + omarchyGlobalWorkspaces + `
o = { rebind = function() error("older Omarchy bindings changed") end }
` + omarchyGlobalWorkspaces
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(lua, path).CombinedOutput(); err != nil {
		t.Fatalf("generated handoff failed: %v\n%s", err, output)
	}
}

// Both persistence policies let the move binding pin what they make
// persistent: every assigned workspace, or only each display's default (#123).
func TestOmarchyHandoffListsThePlansPersistentWorkspaces(t *testing.T) {
	monitors := []hypr.Monitor{
		{Name: "eDP-1", Description: "Laptop panel", Width: 1920, Height: 1080, RefreshRate: 60, Scale: 1},
		{Name: "DP-1", Description: "Desk display", Width: 2560, Height: 1440, RefreshRate: 60, Scale: 1, X: 1920},
	}
	for _, tc := range []struct {
		persistAll bool
		want       string
	}{
		{true, `local persistent = { ["1"] = true, ["2"] = true, ["3"] = true, ["4"] = true, ["5"] = true,`},
		{false, `local persistent = { ["1"] = true, ["3"] = true }`},
	} {
		p := profile.FromMonitors("Desk", monitors)
		p.Workspaces = profile.WorkspaceSettings{Enabled: true, Strategy: profile.WorkspaceStrategySequential, GroupSize: 2, PersistAll: tc.persistAll}
		got, err := RenderConfig(p, monitors, Options{Format: config.HyprConfigLua, UseMonitorV2: true})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, tc.want) || strings.Contains(got, "hyprmoncfg:persistent") {
			t.Fatalf("persistAll=%v: want %s\n%s", tc.persistAll, tc.want, got)
		}
	}
}

// Omarchy's scale keys write monitors.lua, which the generated file
// overrides, so they go to hyprmoncfg scale instead (#131).
func TestOmarchyScaleKeysChangeTheProfile(t *testing.T) {
	monitors := []hypr.Monitor{{Name: "eDP-1", Description: "Panel", Width: 2880, Height: 1800, RefreshRate: 60, Scale: 2}}
	p := profile.FromMonitors("Laptop", monitors)
	got, err := RenderConfig(p, monitors, Options{Format: config.HyprConfigLua, UseMonitorV2: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, omarchyScaleKeys) {
		t.Fatalf("scale keys not taken over\n%s", got)
	}
	legacy, err := RenderConfig(p, monitors, Options{Format: config.HyprConfigLegacy, UseMonitorV2: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(legacy, "hyprmoncfg scale") {
		t.Fatal("hyprlang configs are not Omarchy's and keep their keys")
	}

	lua, err := exec.LookPath("lua")
	if err != nil {
		t.Skip("Lua interpreter is required for the generated-config runtime check")
	}
	path := filepath.Join(t.TempDir(), "scale.lua")
	script := `
local bound = {}
o = { rebind = function(key, description, command) bound[key] = command end }
` + omarchyScaleKeys + `
assert(bound["SUPER + SLASH"] == "hyprmoncfg scale up" and bound["SUPER + ALT + SLASH"] == "hyprmoncfg scale down")
o = nil
` + omarchyScaleKeys
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(lua, path).CombinedOutput(); err != nil {
		t.Fatalf("scale key section failed: %v\n%s", err, output)
	}
}

// Omarchy binds its scale keys by key code on layouts that need Shift for "/",
// where a SLASH bind never fires (#151). Its keyboard module says which key.
func TestOmarchyScaleKeysReplaceTheKeyOmarchyBinds(t *testing.T) {
	lua, err := exec.LookPath("lua")
	if err != nil {
		t.Skip("Lua interpreter is required for the generated-config runtime check")
	}
	for name, tc := range map[string]struct{ module, key string }{
		"a layout that needs Shift":          {`return { key = function(name) assert(name == "SLASH"); return "code:61" end }`, "code:61"},
		"a layout that does not":             {`return { key = function(name) return name end }`, "SLASH"},
		"a module without key lookup":        {`return { selected = function() return {} end }`, "SLASH"},
		"a key lookup that fails":            {`return { key = function() error("broken") end }`, "SLASH"},
		"a key lookup without an answer":     {`return { key = function() end }`, "SLASH"},
		"a module that is not a table":       {`return true`, "SLASH"},
		"a module that does not load":        {`error("broken")`, "SLASH"},
		"an Omarchy without keyboard module": {"", "SLASH"},
	} {
		t.Run(name, func(t *testing.T) {
			script := `
package.path, package.cpath = "", ""
local module, key = ` + luaQuote(tc.module) + `, ` + luaQuote(tc.key) + `
if module ~= "" then
  package.preload["default.hypr.keyboard"] = assert(load(module))
end
local bound = {
  ["SUPER + " .. key] = "omarchy-hyprland-monitor-scaling up",
  ["SUPER + ALT + " .. key] = "omarchy-hyprland-monitor-scaling down",
}
o = { rebind = function(keys, description, command) bound[keys] = command end }
` + omarchyScaleKeys + `
local count = 0
for keys, command in pairs(bound) do
  count = count + 1
  assert(command:find("^hyprmoncfg scale "), keys .. " still runs " .. command)
end
assert(count == 2, "expected two scale keys, got " .. count)
assert(bound["SUPER + " .. key] == "hyprmoncfg scale up")
assert(bound["SUPER + ALT + " .. key] == "hyprmoncfg scale down")
`
			path := filepath.Join(t.TempDir(), "scale_key.lua")
			if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
				t.Fatal(err)
			}
			if output, err := exec.Command(lua, path).CombinedOutput(); err != nil {
				t.Fatalf("scale key section failed: %v\n%s", err, output)
			}
		})
	}
}
