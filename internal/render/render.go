package render

import (
	_ "embed"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/crmne/hyprmoncfg/internal/config"
	"github.com/crmne/hyprmoncfg/internal/hypr"
	"github.com/crmne/hyprmoncfg/internal/profile"
	"github.com/crmne/hyprmoncfg/internal/scaling"
)

//go:embed omarchy_workspaces.lua
var omarchyGlobalWorkspaces string

// omarchyMonitorPanelHandoff stops the Omarchy display panel's saved settings
// from overriding this file. Loading last is not enough: Omarchy reapplies them
// from its monitor.added handler, after the config has loaded.
const omarchyMonitorPanelHandoff = `-- hyprmoncfg owns monitor configuration, so Omarchy's display panel settings stand down.
omarchy_monitor_panel_settings = false`

// omarchyScaleKeys points Omarchy's monitor scaling keys at hyprmoncfg. Its
// own command writes monitors.lua and reloads, and this file, loaded last,
// puts the profile's scale straight back (#131). hyprmoncfg scale saves the
// new scale to the profile instead.
//
// Omarchy names the key through its keyboard module (4.6): by key code on
// layouts that type "/" only with Shift, where a SLASH bind never fires (#151).
// Omarchy releases without the module bind SLASH.
const omarchyScaleKeys = `-- Omarchy's scale keys would write monitors.lua, which this file overrides.
-- hyprmoncfg saves the new scale to the profile in use instead.
if type(o) == "table" and type(o.rebind) == "function" then
  local found, slash = pcall(function() return require("default.hypr.keyboard").key("SLASH") end)
  if not found or type(slash) ~= "string" then slash = "SLASH" end
  o.rebind("SUPER + " .. slash, "Monitor scaling up", "hyprmoncfg scale up")
  o.rebind("SUPER + ALT + " .. slash, "Monitor scaling down", "hyprmoncfg scale down")
end`

// omarchyMirrorToggle keeps Omarchy's Mirror Display action working. Its toggle
// is a Lua file loaded before this one, so its rules would otherwise be replaced
// by the profile's.
const omarchyMirrorToggle = `-- Omarchy's Mirror Display toggle takes effect over the profile while it is on.
do
  local state = os.getenv("XDG_STATE_HOME") or (os.getenv("HOME") .. "/.local/state")
  local path = state .. "/omarchy/toggles/hypr/internal-monitor-mirror.lua"
  local file = io.open(path, "r")
  if type(o) == "table" and file then
    file:close()
    dofile(path)
  elseif file then
    file:close()
  end
end`

// omarchyGDKScaleSection takes over GDK_SCALE, which Omarchy's panel settings set
// and leave to this file once they stand down. As there, it follows the lowest
// scale, rounded because GTK only honors integers.
//
// Only for XWayland under force_zero_scaling, where apps see a 1x screen and
// must scale themselves. With that off, XWayland hands X11 clients the
// monitor's own resolution and the compositor scales them, so pinning
// GDK_SCALE as well applies the scale twice and magnifies those apps.
func omarchyGDKScaleSection(matched []matchedOutput, xwaylandScalesX11 bool) string {
	if xwaylandScalesX11 {
		return ""
	}
	lowest := 0.0
	for _, item := range matched {
		if !item.config.Enabled || item.config.MirrorOf != "" || item.config.Scale <= 0 {
			continue
		}
		if lowest == 0 || item.config.Scale < lowest {
			lowest = item.config.Scale
		}
	}
	if lowest == 0 {
		return ""
	}
	gdkScale := strconv.Itoa(int(math.Max(1, math.Floor(lowest+0.5))))
	// hl.env only changes Hyprland's own environment. Apps started through
	// systemd or D-Bus activation (uwsm-app, Omarchy's launcher) keep the
	// value uwsm exported at login, so every evaluation of this file also
	// pushes it there: a profile switch, a revert and a plain reload alike.
	return fmt.Sprintf("-- Omarchy leaves GDK_SCALE to this file.\nif type(o) == \"table\" then\n  hl.env(\"GDK_SCALE\", %q)\n  hl.exec_cmd(%q)\nend",
		gdkScale, "dbus-update-activation-environment --systemd GDK_SCALE="+gdkScale)
}

type Options struct {
	Format       config.HyprConfigFormat
	UseMonitorV2 bool
	// PrepareDisconnected permits wake rules when every output is absent.
	PrepareDisconnected bool
	// XWaylandScalesX11 means XWayland gives X11 clients their monitor's own
	// resolution and the compositor scales them, so GDK_SCALE must be left
	// alone instead of pinning a second scale on top.
	XWaylandScalesX11 bool
}

func RenderHyprlandConfig(p profile.Profile, monitors []hypr.Monitor, useV2 bool) (string, error) {
	return RenderConfig(p, monitors, Options{Format: config.HyprConfigLegacy, UseMonitorV2: useV2})
}

func RenderConfig(p profile.Profile, monitors []hypr.Monitor, opts Options) (string, error) {
	if opts.Format == config.HyprConfigLua {
		return renderLuaConfig(p, monitors, opts.UseMonitorV2, opts.PrepareDisconnected, opts.XWaylandScalesX11)
	}
	return renderLegacyConfig(p, monitors, opts.UseMonitorV2, opts.PrepareDisconnected)
}

// LiveOutputRule renders the rule for one connected output as a live command:
// Lua code for `hyprctl eval` with a Lua config, or a `keyword monitor` value
// otherwise. It is false when the profile has no enabled rule for the output.
func LiveOutputRule(p profile.Profile, monitors []hypr.Monitor, connector string, opts Options) (string, bool) {
	p = profile.ExtendConnected(p, monitors)
	p.Normalize()
	resolver := profile.NewMonitorResolver(monitors)
	matched, _ := resolveProfileOutputs(p, resolver)
	for _, item := range matched {
		if item.monitor.Name != connector || !item.config.Enabled || item.config.MirrorOf != "" {
			continue
		}
		identifier := resolver.SelectorForOutput(item.config, item.monitor)
		if opts.Format != config.HyprConfigLua {
			return CommandForOutput(item.monitor.Name, item.config, ""), true
		}
		if opts.UseMonitorV2 {
			return renderLuaMonitorCall(identifier, item.config, ""), true
		}
		return "hl.monitor(" + luaQuote(CommandForOutput(identifier, item.config, "")) + ")", true
	}
	return "", false
}

func ProfileMonitors(p profile.Profile) []hypr.Monitor {
	p.Normalize()
	monitors := make([]hypr.Monitor, 0, len(p.Outputs))
	for _, output := range p.Outputs {
		name := strings.TrimSpace(output.Name)
		if name == "" {
			name = strings.TrimSpace(output.Key)
		}
		monitors = append(monitors, hypr.Monitor{
			Name:        name,
			Description: strings.TrimSpace(output.Description),
			Make:        output.Make,
			Model:       output.Model,
			Serial:      output.Serial,
			Width:       output.Width,
			Height:      output.Height,
			RefreshRate: output.Refresh,
			X:           output.X,
			Y:           output.Y,
			Scale:       output.Scale,
			Transform:   output.Transform,
			VRR:         hypr.VRRMode(output.VRR),
			Disabled:    !output.Enabled,
		})
	}

	byOutputKey := make(map[string]string, len(p.Outputs))
	for i, output := range p.Outputs {
		byOutputKey[output.Key] = monitors[i].Name
	}
	for i, output := range p.Outputs {
		if output.MirrorOf == "" {
			continue
		}
		monitors[i].MirrorOf = byOutputKey[output.MirrorOf]
	}

	return monitors
}

func CommandForOutput(name string, out profile.OutputConfig, mirrorTarget string) string {
	if !out.Enabled {
		return fmt.Sprintf("%s,disable", name)
	}
	mode := strings.TrimSpace(out.NormalizedMode())
	if mode == "" {
		mode = "preferred"
	}
	mode = strings.TrimSuffix(mode, "Hz")

	x := out.X
	y := out.Y
	transform := out.Transform
	if transform < 0 || transform > 7 {
		transform = 0
	}

	vrr := out.VRR
	if !profile.ValidVRRMode(vrr) {
		vrr = 0
	}

	cmd := fmt.Sprintf("%s,%s,%dx%d,%s,transform,%d,vrr,%d", name, mode, x, y, scaling.Format(out.Scale), transform, vrr)
	if out.Bitdepth > 0 && out.Bitdepth != 8 {
		cmd += fmt.Sprintf(",bitdepth,%d", out.Bitdepth)
	}
	if out.CM != "" && out.CM != "srgb" {
		cmd += ",cm," + out.CM
	}
	if out.SDRBrightness != 0 && out.SDRBrightness != 1.0 {
		cmd += ",sdrbrightness," + formatFloat(out.SDRBrightness, 2)
	}
	if out.SDRSaturation != 0 && out.SDRSaturation != 1.0 {
		cmd += ",sdrsaturation," + formatFloat(out.SDRSaturation, 2)
	}
	if out.SDREOTF != "" && out.SDREOTF != "default" {
		// v1 uses numeric: 0=default, 1=srgb, 2=gamma22
		switch out.SDREOTF {
		case "srgb":
			cmd += ",sdr_eotf,1"
		case "gamma22":
			cmd += ",sdr_eotf,2"
		}
	}
	if out.ICC != "" {
		cmd += ",icc," + out.ICC
	}
	if mirrorTarget != "" {
		cmd += ",mirror," + mirrorTarget
	}
	return cmd
}

func WorkspaceRuleCommand(workspace string, monitorSelector string, isDefault bool, persistent bool) string {
	parts := []string{
		workspace,
		"monitor:" + monitorSelector,
	}
	if isDefault {
		parts = append(parts, "default:true")
	}
	if persistent {
		parts = append(parts, "persistent:true")
	}
	return strings.Join(parts, ", ")
}

func renderLegacyConfig(p profile.Profile, monitors []hypr.Monitor, useV2, prepareDisconnected bool) (string, error) {
	p = profile.ExtendConnected(p, monitors)
	p.Normalize()
	resolver := profile.NewMonitorResolver(monitors)
	matched, matchedByKey := resolveProfileOutputs(p, resolver)
	if len(matched) == 0 && !(prepareDisconnected && len(monitors) == 0 && len(disconnectedOutputs(p, monitors, resolver)) > 0) {
		return "", fmt.Errorf("profile %q does not match any connected monitor", p.Name)
	}

	monitorBlocks := make([]string, 0, len(matched))
	for _, item := range matched {
		mirrorTarget := ""
		if item.config.MirrorOf != "" {
			if target, ok := matchedByKey[item.config.MirrorOf]; ok {
				mirrorTarget = legacyHyprlangSelector(resolver.SelectorForOutput(target.config, target.monitor), target.monitor)
			}
		}
		identifier := legacyHyprlangSelector(resolver.SelectorForOutput(item.config, item.monitor), item.monitor)
		if useV2 {
			monitorBlocks = append(monitorBlocks, renderMonitorV2Block(hyprlangEscape(identifier), item.config, hyprlangEscape(mirrorTarget)))
			continue
		}
		monitorBlocks = append(monitorBlocks, "monitor = "+hyprlangEscape(CommandForOutput(identifier, item.config, mirrorTarget)))
	}
	for _, monitor := range profile.OmittedMonitors(p, monitors) {
		identifier := legacyHyprlangSelector(selectorForMonitor(resolver, monitor), monitor)
		disabled := profile.OutputConfig{Enabled: false}
		if useV2 {
			monitorBlocks = append(monitorBlocks, renderMonitorV2Block(hyprlangEscape(identifier), disabled, ""))
		} else {
			monitorBlocks = append(monitorBlocks, "monitor = "+hyprlangEscape(CommandForOutput(identifier, disabled, "")))
		}
	}
	for _, output := range disconnectedOutputs(p, monitors, resolver) {
		identifier := "desc:" + strings.TrimSpace(output.Description)
		// An absent output has no connector to fall back to.
		if hyprlangDescSelectorNeedsConnector(identifier) {
			continue
		}
		if useV2 {
			monitorBlocks = append(monitorBlocks, renderMonitorV2Block(hyprlangEscape(identifier), output, ""))
		} else {
			monitorBlocks = append(monitorBlocks, "monitor = "+hyprlangEscape(CommandForOutput(identifier, output, "")))
		}
	}

	workspaceLines := make([]string, 0)
	rules := profile.ResolveOwnWorkspaceRules(p, monitors)
	for _, rule := range rules {
		output, ok := p.OutputByKey(rule.OutputKey)
		if !ok {
			output = profile.OutputConfig{
				Key:  rule.OutputKey,
				Name: rule.OutputName,
			}
		}
		monitor, ok := resolver.ResolveOutput(output)
		if !ok {
			monitor, ok = resolver.Resolve(output.MatchIdentity(), rule.OutputName)
		}
		if !ok {
			continue
		}
		selector := legacyHyprlangSelector(resolver.SelectorForOutput(output, monitor), monitor)
		workspaceLines = append(workspaceLines, "workspace = "+hyprlangEscape(WorkspaceRuleCommand(rule.Workspace, selector, rule.Default, rule.Persistent)))
	}

	sections := []string{config.GeneratedHeader(config.HyprConfigLegacy), strings.Join(monitorBlocks, "\n\n")}
	if len(workspaceLines) > 0 {
		sections = append(sections, strings.Join(workspaceLines, "\n"))
	}
	if p.Workspaces.Enabled && p.Workspaces.Strategy == profile.WorkspaceStrategyPerDisplay && len(workspaceLines) > 0 {
		sections = append(sections, hyprlangPerDisplayBindings(p.Workspaces.PerDisplaySlots()))
	}
	if transform, ok := panelTouchTransform(matched); ok {
		sections = append(sections, fmt.Sprintf("input {\n  touchdevice {\n    transform = %d\n  }\n  tablet {\n    transform = %d\n  }\n}", transform, transform))
	}
	return strings.Join(sections, "\n\n") + "\n", nil
}

func renderLuaConfig(p profile.Profile, monitors []hypr.Monitor, useV2, prepareDisconnected, xwaylandScalesX11 bool) (string, error) {
	p = profile.ExtendConnected(p, monitors)
	p.Normalize()
	resolver := profile.NewMonitorResolver(monitors)
	matched, matchedByKey := resolveProfileOutputs(p, resolver)
	if len(matched) == 0 && !(prepareDisconnected && len(monitors) == 0 && len(disconnectedOutputs(p, monitors, resolver)) > 0) {
		return "", fmt.Errorf("profile %q does not match any connected monitor", p.Name)
	}

	monitorBlocks := make([]string, 0, len(matched))
	for _, item := range matched {
		mirrorTarget := ""
		if item.config.MirrorOf != "" {
			if target, ok := matchedByKey[item.config.MirrorOf]; ok {
				mirrorTarget = resolver.SelectorForOutput(target.config, target.monitor)
			}
		}
		identifier := resolver.SelectorForOutput(item.config, item.monitor)
		if useV2 {
			monitorBlocks = append(monitorBlocks, renderLuaMonitorCall(identifier, item.config, mirrorTarget))
			continue
		}
		monitorBlocks = append(monitorBlocks, "hl.monitor("+luaQuote(CommandForOutput(identifier, item.config, mirrorTarget))+")")
	}
	for _, monitor := range profile.OmittedMonitors(p, monitors) {
		identifier := selectorForMonitor(resolver, monitor)
		disabled := profile.OutputConfig{Enabled: false}
		if useV2 {
			monitorBlocks = append(monitorBlocks, renderLuaMonitorCall(identifier, disabled, ""))
		} else {
			monitorBlocks = append(monitorBlocks, "hl.monitor("+luaQuote(CommandForOutput(identifier, disabled, ""))+")")
		}
	}
	for _, output := range disconnectedOutputs(p, monitors, resolver) {
		identifier := "desc:" + strings.TrimSpace(output.Description)
		if useV2 {
			monitorBlocks = append(monitorBlocks, renderLuaMonitorCall(identifier, output, ""))
		} else {
			monitorBlocks = append(monitorBlocks, "hl.monitor("+luaQuote(CommandForOutput(identifier, output, ""))+")")
		}
	}

	workspaceLines := make([]string, 0)
	perDisplay := perDisplayBlocks{}
	rules := profile.ResolveOwnWorkspaceRules(p, monitors)
	for _, rule := range rules {
		output, ok := p.OutputByKey(rule.OutputKey)
		if !ok {
			output = profile.OutputConfig{Key: rule.OutputKey, Name: rule.OutputName}
		}
		monitor, ok := resolver.ResolveOutput(output)
		if !ok {
			monitor, ok = resolver.Resolve(output.MatchIdentity(), rule.OutputName)
		}
		if !ok {
			continue
		}
		selector := resolver.SelectorForOutput(output, monitor)
		workspaceLines = append(workspaceLines, renderLuaWorkspaceRule(rule.Workspace, selector, rule.Default, rule.Persistent))
		perDisplay.add(rule, selector)
	}

	sections := []string{config.GeneratedHeader(config.HyprConfigLua), omarchyMonitorPanelHandoff, omarchyScaleKeys, strings.Join(monitorBlocks, "\n\n")}
	switch {
	case p.Workspaces.Enabled && p.Workspaces.Strategy == profile.WorkspaceStrategyPerDisplay:
		sections = append(sections, luaPerDisplaySection(p.Workspaces.PerDisplaySlots(), perDisplay, workspaceLines))
	case p.Workspaces.Enabled && assignsNumberedWorkspace(rules):
		sections = append(sections, omarchyGlobalWorkspacesSection(rules))
		if len(workspaceLines) > 0 {
			sections = append(sections, strings.Join(workspaceLines, "\n"))
		}
	case len(workspaceLines) > 0:
		sections = append(sections, strings.Join(workspaceLines, "\n"))
	}
	if section := omarchyGDKScaleSection(matched, xwaylandScalesX11); section != "" {
		sections = append(sections, section)
	}
	sections = append(sections, omarchyMirrorToggle)
	if transform, ok := panelTouchTransform(matched); ok {
		sections = append(sections, fmt.Sprintf("hl.config({ input = { touchdevice = { transform = %d }, tablet = { transform = %d } } })", transform, transform))
	}
	return strings.Join(sections, "\n\n") + "\n", nil
}

func renderMonitorV2Block(identifier string, output profile.OutputConfig, mirrorTarget string) string {
	lines := []string{
		"monitorv2 {",
		"  output = " + identifier,
	}
	if !output.Enabled {
		lines = append(lines, "  disabled = 1", "}")
		return strings.Join(lines, "\n")
	}
	mode := strings.TrimSpace(strings.TrimSuffix(output.NormalizedMode(), "Hz"))
	if mode == "" {
		mode = "preferred"
	}
	lines = append(lines, "  mode = "+hyprlangEscape(mode))
	lines = append(lines, fmt.Sprintf("  position = %dx%d", output.X, output.Y))
	lines = append(lines, "  scale = "+scaling.Format(output.Scale))
	if output.Transform != 0 {
		lines = append(lines, fmt.Sprintf("  transform = %d", output.Transform))
	}
	// Always write VRR. Hyprland falls back to the global misc:vrr when a rule
	// leaves it out, which would quietly override a profile that says off.
	lines = append(lines, fmt.Sprintf("  vrr = %d", output.VRR))
	if output.Bitdepth > 0 && output.Bitdepth != 8 {
		lines = append(lines, fmt.Sprintf("  bitdepth = %d", output.Bitdepth))
	}
	if output.CM != "" && output.CM != "srgb" {
		lines = append(lines, "  cm = "+hyprlangEscape(output.CM))
	}
	if output.SDRBrightness != 0 && output.SDRBrightness != 1.0 {
		lines = append(lines, "  sdrbrightness = "+formatFloat(output.SDRBrightness, 2))
	}
	if output.SDRSaturation != 0 && output.SDRSaturation != 1.0 {
		lines = append(lines, "  sdrsaturation = "+formatFloat(output.SDRSaturation, 2))
	}
	if output.SDRMinLuminance != 0 || output.SDRMaxLuminance != 0 {
		lines = append(lines, "  sdr_min_luminance = "+formatFloat(output.SDRMinLuminance, 3))
		lines = append(lines, fmt.Sprintf("  sdr_max_luminance = %d", output.SDRMaxLuminance))
	}
	if output.MinLuminance != 0 || output.MaxLuminance != 0 {
		lines = append(lines, "  min_luminance = "+formatFloat(output.MinLuminance, 3))
		lines = append(lines, fmt.Sprintf("  max_luminance = %d", output.MaxLuminance))
	}
	if output.MaxAvgLuminance != 0 {
		lines = append(lines, fmt.Sprintf("  max_avg_luminance = %d", output.MaxAvgLuminance))
	}
	if output.SupportsWideColor != 0 {
		lines = append(lines, fmt.Sprintf("  supports_wide_color = %d", output.SupportsWideColor))
	}
	if output.SupportsHDR != 0 {
		lines = append(lines, fmt.Sprintf("  supports_hdr = %d", output.SupportsHDR))
	}
	if output.SDREOTF != "" && output.SDREOTF != "default" {
		lines = append(lines, "  sdr_eotf = "+hyprlangEscape(output.SDREOTF))
	}
	if output.ICC != "" {
		lines = append(lines, "  icc = "+hyprlangEscape(output.ICC))
	}
	if mirrorTarget != "" {
		lines = append(lines, "  mirror = "+mirrorTarget)
	}
	lines = append(lines, "}")
	return strings.Join(lines, "\n")
}

func renderLuaMonitorCall(identifier string, output profile.OutputConfig, mirrorTarget string) string {
	lines := []string{
		"hl.monitor({",
		"  output = " + luaQuote(identifier) + ",",
	}
	if !output.Enabled {
		lines = append(lines, "  disabled = true,", "})")
		return strings.Join(lines, "\n")
	}
	mode := strings.TrimSpace(strings.TrimSuffix(output.NormalizedMode(), "Hz"))
	if mode == "" {
		mode = "preferred"
	}
	lines = append(lines, "  mode = "+luaQuote(mode)+",")
	lines = append(lines, fmt.Sprintf("  position = %s,", luaQuote(fmt.Sprintf("%dx%d", output.X, output.Y))))
	lines = append(lines, "  scale = "+scaling.Format(output.Scale)+",")
	if output.Transform != 0 {
		lines = append(lines, fmt.Sprintf("  transform = %d,", output.Transform))
	}
	// Always write VRR; see renderMonitorV2Block.
	lines = append(lines, fmt.Sprintf("  vrr = %d,", output.VRR))
	if output.Bitdepth > 0 && output.Bitdepth != 8 {
		lines = append(lines, fmt.Sprintf("  bitdepth = %d,", output.Bitdepth))
	}
	if output.CM != "" && output.CM != "srgb" {
		lines = append(lines, "  cm = "+luaQuote(output.CM)+",")
	}
	if output.SDRBrightness != 0 && output.SDRBrightness != 1.0 {
		lines = append(lines, "  sdrbrightness = "+formatFloat(output.SDRBrightness, 2)+",")
	}
	if output.SDRSaturation != 0 && output.SDRSaturation != 1.0 {
		lines = append(lines, "  sdrsaturation = "+formatFloat(output.SDRSaturation, 2)+",")
	}
	if output.SDRMinLuminance != 0 || output.SDRMaxLuminance != 0 {
		lines = append(lines, "  sdr_min_luminance = "+formatFloat(output.SDRMinLuminance, 3)+",")
		lines = append(lines, fmt.Sprintf("  sdr_max_luminance = %d,", output.SDRMaxLuminance))
	}
	if output.MinLuminance != 0 || output.MaxLuminance != 0 {
		lines = append(lines, "  min_luminance = "+formatFloat(output.MinLuminance, 3)+",")
		lines = append(lines, fmt.Sprintf("  max_luminance = %d,", output.MaxLuminance))
	}
	if output.MaxAvgLuminance != 0 {
		lines = append(lines, fmt.Sprintf("  max_avg_luminance = %d,", output.MaxAvgLuminance))
	}
	if output.SupportsWideColor != 0 {
		lines = append(lines, fmt.Sprintf("  supports_wide_color = %d,", output.SupportsWideColor))
	}
	if output.SupportsHDR != 0 {
		lines = append(lines, fmt.Sprintf("  supports_hdr = %d,", output.SupportsHDR))
	}
	if output.SDREOTF != "" && output.SDREOTF != "default" {
		lines = append(lines, "  sdr_eotf = "+luaQuote(output.SDREOTF)+",")
	}
	if output.ICC != "" {
		lines = append(lines, "  icc = "+luaQuote(output.ICC)+",")
	}
	if mirrorTarget != "" {
		lines = append(lines, "  mirror = "+luaQuote(mirrorTarget)+",")
	}
	lines = append(lines, "})")
	return strings.Join(lines, "\n")
}

func renderLuaWorkspaceRule(workspace string, monitorSelector string, isDefault bool, persistent bool) string {
	parts := []string{
		"workspace = " + luaQuote(workspace),
		"monitor = " + luaQuote(monitorSelector),
	}
	if isDefault {
		parts = append(parts, "default = true")
	}
	if persistent {
		parts = append(parts, "persistent = true")
	}
	return "hl.workspace_rule({ " + strings.Join(parts, ", ") + " })"
}

func formatFloat(v float64, precision int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	s := strconv.FormatFloat(v, 'f', precision, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

func luaQuote(value string) string {
	var b strings.Builder
	b.Grow(len(value) + 2)
	b.WriteByte('"')
	for i := 0; i < len(value); i++ {
		switch c := value[i]; c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 || c == 0x7f || c >= 0x80 {
				b.WriteString(fmt.Sprintf(`\%03d`, c))
				continue
			}
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func hyprlangEscape(value string) string {
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "#", "##")
	value = hyprlangEscapeExpressionStarts(value)
	value = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(value)
	return value
}

func hyprlangEscapeExpressionStarts(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	for i := 0; i < len(value); {
		if value[i] != '{' {
			b.WriteByte(value[i])
			i++
			continue
		}

		j := i
		for j < len(value) && value[j] == '{' {
			j++
		}
		if j-i == 1 {
			b.WriteByte('{')
		} else {
			for ; i < j; i++ {
				b.WriteString(`\{`)
			}
			continue
		}
		i = j
	}
	return b.String()
}

func legacyHyprlangSelector(selector string, monitor hypr.Monitor) string {
	if hyprlangDescSelectorNeedsConnector(selector) {
		if name := strings.TrimSpace(monitor.Name); name != "" {
			return name
		}
	}
	return selector
}

func hyprlangDescSelectorNeedsConnector(selector string) bool {
	desc, ok := strings.CutPrefix(strings.TrimSpace(selector), "desc:")
	return ok && strings.ContainsAny(desc, "$,\r\n")
}

type matchedOutput struct {
	config  profile.OutputConfig
	monitor hypr.Monitor
}

func resolveProfileOutputs(p profile.Profile, resolver profile.MonitorResolver) ([]matchedOutput, map[string]matchedOutput) {
	matched := make([]matchedOutput, 0, len(p.Outputs))
	matchedByKey := make(map[string]matchedOutput, len(p.Outputs))
	for _, output := range p.Outputs {
		monitor, ok := resolver.ResolveOutput(output)
		if !ok {
			continue
		}
		item := matchedOutput{config: output, monitor: monitor}
		matched = append(matched, item)
		matchedByKey[output.Key] = item
	}
	return matched, matchedByKey
}

// disconnectedOutputs returns the profile's enabled outputs that are not
// connected right now, so the generated config keeps their rules. Without one,
// a reconnected display first comes up in Hyprland's default mode and is then
// switched to the saved mode by the next apply. That second modeset lands while
// slow displays are still waking, which can knock them off the link again, over
// and over. With the rule in place Hyprland sets the saved mode the first time.
//
// A rule for an absent display must name it by hardware description alone. A
// connector name could match a different display plugged into that port, so
// outputs without an unambiguous description are left out, as are mirrors,
// built-in panels, and descriptions shared with a connected display.
func disconnectedOutputs(p profile.Profile, monitors []hypr.Monitor, resolver profile.MonitorResolver) []profile.OutputConfig {
	descriptions := make(map[string]int, len(p.Outputs)+len(monitors))
	for _, output := range p.Outputs {
		descriptions[strings.ToLower(strings.TrimSpace(output.Description))]++
	}
	for _, monitor := range monitors {
		descriptions[strings.ToLower(strings.TrimSpace(monitor.Description))]++
	}

	var outputs []profile.OutputConfig
	for _, output := range p.Outputs {
		if _, connected := resolver.ResolveOutput(output); connected {
			continue
		}
		desc := strings.ToLower(strings.TrimSpace(output.Description))
		if !output.Enabled || output.MirrorOf != "" || desc == "" || descriptions[desc] != 1 ||
			hypr.IsInternalConnector(output.Name) {
			continue
		}
		outputs = append(outputs, output)
	}
	return outputs
}

func selectorForMonitor(resolver profile.MonitorResolver, monitor hypr.Monitor) string {
	return resolver.SelectorForOutput(profile.OutputConfig{
		MatchKey: monitor.HardwareKey(),
		Name:     monitor.Name,
	}, monitor)
}

// panelTouchTransform is the transform of a connected built-in panel,
// whether fixed or automatic, which its touchscreen and pen must follow: Hyprland does
// not turn touch input with the monitor. These settings are global, so an
// external drawing tablet turns with the panel too.
func panelTouchTransform(matched []matchedOutput) (int, bool) {
	for _, item := range matched {
		if item.monitor.IsInternal() && item.config.Enabled && item.config.MirrorOf == "" {
			return item.config.Transform, true
		}
	}
	return 0, false
}

// assignsNumberedWorkspace reports whether a plan places any numbered
// workspace. Only such a plan takes Omarchy's number keys and cycling over to
// global IDs; a plan of named or special workspaces alone leaves Omarchy's
// per-monitor workspaces and shortcuts as they are.
func assignsNumberedWorkspace(rules []profile.WorkspaceRule) bool {
	for _, rule := range rules {
		if id, err := strconv.Atoi(strings.TrimSpace(rule.Workspace)); err == nil && id > 0 {
			return true
		}
	}
	return false
}

// omarchyGlobalWorkspacesSection is the Omarchy workspace handoff, carrying the
// plan's persistent workspaces so moving one to another monitor can pin it
// there for the session.
func omarchyGlobalWorkspacesSection(rules []profile.WorkspaceRule) string {
	ids := make([]string, 0, len(rules))
	seen := make(map[string]bool, len(rules))
	for _, rule := range rules {
		id := strings.TrimSpace(rule.Workspace)
		if !rule.Persistent || id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, "["+luaQuote(id)+"] = true")
	}
	table := "{}"
	if len(ids) > 0 {
		table = "{ " + strings.Join(ids, ", ") + " }"
	}
	return strings.Replace(strings.TrimSpace(omarchyGlobalWorkspaces), "local persistent = {} -- hyprmoncfg:persistent", "local persistent = "+table, 1)
}
