package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "hyprland.lua")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func readConfig(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	return string(content)
}

const (
	longLuaInclude  = `do local path = (os.getenv("XDG_CONFIG_HOME") or os.getenv("HOME") .. "/.config") .. "/hypr/hyprmoncfg-monitors.lua"; local file = io.open(path, "r"); if file then file:close(); dofile(path) end end`
	shortLuaInclude = `do local path = os.getenv("HOME") .. "/.config/hypr/hyprmoncfg-monitors.lua"; local file = io.open(path, "r"); if file then file:close(); dofile(path) end end`
)

// The daemon often starts before the session exports XDG_CONFIG_HOME, while a
// terminal has it. Both must write the same line, or each rewrites the other's
// include forever (issue #137).
func TestIncludeLineDoesNotDependOnTheWritersEnvironment(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	target := "/home/someone/.config/hypr/hyprmoncfg-monitors.lua"
	legacyTarget := "/home/someone/.config/hypr/hyprmoncfg-monitors.conf"

	t.Setenv("XDG_CONFIG_HOME", "")
	withoutLua, withoutLegacy := IncludeLine(HyprConfigLua, target), IncludeLine(HyprConfigLegacy, legacyTarget)
	t.Setenv("XDG_CONFIG_HOME", "/home/someone/.config")
	withLua, withLegacy := IncludeLine(HyprConfigLua, target), IncludeLine(HyprConfigLegacy, legacyTarget)

	if withoutLua != longLuaInclude || withLua != longLuaInclude {
		t.Fatalf("expected the same Lua include either way, got %q and %q", withoutLua, withLua)
	}
	if withoutLegacy != "source = ~/.config/hypr/hyprmoncfg-monitors.conf" || withLegacy != withoutLegacy {
		t.Fatalf("expected the same legacy include either way, got %q and %q", withoutLegacy, withLegacy)
	}
}

// Someone who really moved their config home still needs a line that reaches
// the file hyprmoncfg wrote.
func TestIncludeLineFollowsAMovedConfigHome(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	t.Setenv("XDG_CONFIG_HOME", "/home/someone/dotfiles/config")

	lua := IncludeLine(HyprConfigLua, "/home/someone/dotfiles/config/hypr/hyprmoncfg-monitors.lua")
	if lua != longLuaInclude {
		t.Fatalf("expected the include to resolve through XDG_CONFIG_HOME, got %q", lua)
	}

	// hyprlang does not expand environment variables in source, so a legacy
	// include names the target from the home directory instead of ~/.config.
	legacy := IncludeLine(HyprConfigLegacy, "/home/someone/dotfiles/config/hypr/hyprmoncfg-monitors.conf")
	if legacy != "source = ~/dotfiles/config/hypr/hyprmoncfg-monitors.conf" {
		t.Fatalf("legacy include = %q", legacy)
	}

	t.Setenv("XDG_CONFIG_HOME", "/data/config")
	outside := IncludeLine(HyprConfigLegacy, "/data/config/hypr/hyprmoncfg-monitors.conf")
	if outside != "source = /data/config/hypr/hyprmoncfg-monitors.conf" {
		t.Fatalf("legacy include outside the home = %q", outside)
	}
}

// Both spellings older versions wrote already load the target, so neither the
// daemon nor the CLI may touch a config that has one settled at its end.
func TestEnsureIncludedLeavesEitherOlderLuaFormAlone(t *testing.T) {
	target := "/home/someone/.config/hypr/hyprmoncfg-monitors.lua"
	for form, existing := range map[string]string{"long": longLuaInclude, "short": shortLuaInclude} {
		for _, xdg := range []string{"", "/home/someone/.config"} {
			t.Run(fmt.Sprintf("%s form, XDG_CONFIG_HOME=%q", form, xdg), func(t *testing.T) {
				t.Setenv("HOME", "/home/someone")
				t.Setenv("XDG_CONFIG_HOME", xdg)
				original := "require(\"default.hypr.omarchy\")\n\n" + includeComment(HyprConfigLua) + "\n" + existing + "\n"
				path := writeConfig(t, original)

				result, err := EnsureIncluded(path, HyprConfigLua, target)
				if err != nil {
					t.Fatalf("EnsureIncluded: %v", err)
				}
				if result.Changed() || result.Written != nil {
					t.Fatalf("expected a settled config to be left alone, got %+v", result)
				}
				if result.Line != existing {
					t.Fatalf("expected the line as it appears, got %q", result.Line)
				}
				if got := readConfig(t, path); got != original {
					t.Fatalf("config was rewritten:\n%s", got)
				}
			})
		}
	}
}

// When the include has to move anyway, it moves as the current form, once, and
// then stays put whichever environment the next writer has.
func TestEnsureIncludedMigratesAnOlderFormOnceWhenItMoves(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	t.Setenv("XDG_CONFIG_HOME", "")
	target := "/home/someone/.config/hypr/hyprmoncfg-monitors.lua"
	path := writeConfig(t, "require(\"hypr.monitors\")\n"+includeComment(HyprConfigLua)+"\n"+shortLuaInclude+"\nrequire(\"default.hypr.toggles\")\n")

	result, err := EnsureIncluded(path, HyprConfigLua, target)
	if err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}
	if !result.MovedLast || result.Added {
		t.Fatalf("expected the include to be moved, got %+v", result)
	}
	content := readConfig(t, path)
	if strings.Contains(content, shortLuaInclude) || strings.Count(content, longLuaInclude) != 1 {
		t.Fatalf("expected exactly one include in the current form, got:\n%s", content)
	}
	if !strings.HasSuffix(content, longLuaInclude+"\n") {
		t.Fatalf("expected the include to end up last, got:\n%s", content)
	}

	for _, xdg := range []string{"/home/someone/.config", "", "/home/someone/.config"} {
		t.Setenv("XDG_CONFIG_HOME", xdg)
		again, err := EnsureIncluded(path, HyprConfigLua, target)
		if err != nil {
			t.Fatalf("EnsureIncluded with XDG_CONFIG_HOME=%q: %v", xdg, err)
		}
		if again.Changed() || readConfig(t, path) != content {
			t.Fatalf("XDG_CONFIG_HOME=%q rewrote a settled config: %+v", xdg, again)
		}
	}
}

// Two writers that disagree about XDG_CONFIG_HOME, taking turns on a fresh
// config, write it exactly once between them.
func TestEnsureIncludedSettlesAcrossAlternatingWriters(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	target := "/home/someone/.config/hypr/hyprmoncfg-monitors.lua"
	path := writeConfig(t, "require(\"default.hypr.omarchy\")\n")

	writes := 0
	for i := 0; i < 6; i++ {
		xdg := ""
		if i%2 == 1 {
			xdg = "/home/someone/.config"
		}
		t.Setenv("XDG_CONFIG_HOME", xdg)
		result, err := EnsureIncluded(path, HyprConfigLua, target)
		if err != nil {
			t.Fatalf("EnsureIncluded: %v", err)
		}
		if result.Changed() {
			writes++
		}
	}
	if writes != 1 {
		t.Fatalf("expected one write in total, got %d:\n%s", writes, readConfig(t, path))
	}
}

// A moved config home makes the $HOME/.config spelling point at the wrong
// file, so it must be replaced rather than accepted.
func TestEnsureIncludedReplacesAShortFormThatMissesAMovedConfigHome(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	t.Setenv("XDG_CONFIG_HOME", "/home/someone/dotfiles/config")
	target := "/home/someone/dotfiles/config/hypr/hyprmoncfg-monitors.lua"
	path := writeConfig(t, "require(\"default.hypr.omarchy\")\n\n"+includeComment(HyprConfigLua)+"\n"+shortLuaInclude+"\n")

	result, err := EnsureIncluded(path, HyprConfigLua, target)
	if err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}
	if !result.Changed() {
		t.Fatal("expected the stale include to be replaced")
	}
	content := readConfig(t, path)
	if strings.Contains(content, shortLuaInclude) || !strings.HasSuffix(content, longLuaInclude+"\n") {
		t.Fatalf("expected only the current include, got:\n%s", content)
	}
}

func TestEnsureIncludedLegacyStaysPutAcrossEnvironmentsAndKeepsAbsoluteForm(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	target := "/home/someone/.config/hypr/hyprmoncfg-monitors.conf"
	path := writeConfig(t, "source = ~/.config/hypr/monitors.conf\n")

	if _, err := EnsureIncluded(path, HyprConfigLegacy, target); err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}
	content := readConfig(t, path)
	for _, xdg := range []string{"", "/home/someone/.config"} {
		t.Setenv("XDG_CONFIG_HOME", xdg)
		if result, err := EnsureIncluded(path, HyprConfigLegacy, target); err != nil || result.Changed() {
			t.Fatalf("XDG_CONFIG_HOME=%q: %+v, %v", xdg, result, err)
		}
	}
	if readConfig(t, path) != content {
		t.Fatal("settled legacy config was rewritten")
	}

	// An absolute source an older version wrote also loads the target.
	absolute := "source = ~/.config/hypr/monitors.conf\n\n" + includeComment(HyprConfigLegacy) + "\nsource = " + target + "\n"
	path = writeConfig(t, absolute)
	if result, err := EnsureIncluded(path, HyprConfigLegacy, target); err != nil || result.Changed() {
		t.Fatalf("absolute legacy include: %+v, %v", result, err)
	}
	if readConfig(t, path) != absolute {
		t.Fatal("absolute legacy include was rewritten")
	}
}

func TestIncludeLineResolvesTheHomeAtLoadTime(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	t.Setenv("XDG_CONFIG_HOME", "/home/someone/.config")

	lua := IncludeLine(HyprConfigLua, "/home/someone/.config/hypr/hyprmoncfg-monitors.lua")
	if strings.Contains(lua, "/home/someone") {
		t.Fatalf("expected no machine-specific prefix in %q", lua)
	}
	for _, want := range []string{"dofile(", "XDG_CONFIG_HOME", "HOME", "/hypr/hyprmoncfg-monitors.lua"} {
		if !strings.Contains(lua, want) {
			t.Fatalf("expected %q in %q", want, lua)
		}
	}
	if strings.Contains(lua, "require(") {
		t.Fatalf("require depends on package.path and caches, expected dofile in %q", lua)
	}

	legacy := IncludeLine(HyprConfigLegacy, "/home/someone/.config/hypr/hyprmoncfg-monitors.conf")
	if legacy != "source = ~/.config/hypr/hyprmoncfg-monitors.conf" {
		t.Fatalf("legacy include = %q", legacy)
	}

	// A target the user pointed somewhere else has to be named outright.
	outside := IncludeLine(HyprConfigLua, "/etc/hypr/custom.lua")
	if outside != `do local path = "/etc/hypr/custom.lua"; local file = io.open(path, "r"); if file then file:close(); dofile(path) end end` {
		t.Fatalf("outside include = %q", outside)
	}
}

func TestVerifyLoadedLastRejectsAMissingGeneratedConfig(t *testing.T) {
	target := filepath.Join(t.TempDir(), "hyprmoncfg-monitors.lua")
	path := writeConfig(t, IncludeLine(HyprConfigLua, target)+"\n")

	err := VerifyLoadedLast(path, HyprConfigLua, target)
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("expected the missing generated file to fail verification, got %v", err)
	}
}

func TestEnsureIncludedAppendsOnceAndStaysPut(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/home/someone/.config")
	const original = "require(\"default.hypr.omarchy\")\nrequire(\"hypr.monitors\")\nrequire(\"default.hypr.toggles\")\n"
	path := writeConfig(t, original)
	target := "/home/someone/.config/hypr/hyprmoncfg-monitors.lua"

	first, err := EnsureIncluded(path, HyprConfigLua, target)
	if err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}
	if !first.Added || first.MovedLast {
		t.Fatalf("expected the include to be added, got %+v", first)
	}

	content := readConfig(t, path)
	if !strings.HasPrefix(content, original) {
		t.Fatalf("expected every original line to survive, got:\n%s", content)
	}
	if !strings.HasSuffix(content, first.Line+"\n") {
		t.Fatalf("expected the include to be last, got:\n%s", content)
	}

	// Starting the daemon again, or applying again, must not keep rewriting.
	second, err := EnsureIncluded(path, HyprConfigLua, target)
	if err != nil {
		t.Fatalf("second EnsureIncluded: %v", err)
	}
	if second.Changed() {
		t.Fatalf("expected a settled config to be left alone, got %+v", second)
	}
	if readConfig(t, path) != content {
		t.Fatal("expected the settled config to be byte for byte the same")
	}
}

func TestEnsureIncludedMovesItselfBackToTheEnd(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/home/someone/.config")
	target := "/home/someone/.config/hypr/hyprmoncfg-monitors.lua"
	line := IncludeLine(HyprConfigLua, target)

	// Something was appended after our include, so its rules would win.
	path := writeConfig(t, "require(\"hypr.monitors\")\n"+line+"\nrequire(\"default.hypr.toggles\")\n")

	result, err := EnsureIncluded(path, HyprConfigLua, target)
	if err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}
	if result.Added || !result.MovedLast {
		t.Fatalf("expected the include to be moved rather than added, got %+v", result)
	}

	content := readConfig(t, path)
	if strings.Count(content, line) != 1 {
		t.Fatalf("expected exactly one include, got:\n%s", content)
	}
	if !strings.HasSuffix(content, line+"\n") {
		t.Fatalf("expected the include to end up last, got:\n%s", content)
	}
	if !strings.Contains(content, "require(\"default.hypr.toggles\")") {
		t.Fatalf("expected the appended line to survive, got:\n%s", content)
	}
}

func TestEnsureIncludedHandlesLegacyConfigs(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	t.Setenv("XDG_CONFIG_HOME", "/home/someone/.config")
	target := "/home/someone/.config/hypr/hyprmoncfg-monitors.conf"
	path := writeConfig(t, "source = ~/.config/hypr/monitors.conf\n")

	result, err := EnsureIncluded(path, HyprConfigLegacy, target)
	if err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}
	if !result.Added {
		t.Fatalf("expected the source line to be added, got %+v", result)
	}

	content := readConfig(t, path)
	if !strings.Contains(content, "source = ~/.config/hypr/monitors.conf") {
		t.Fatalf("expected the existing source to survive, got:\n%s", content)
	}
	if !strings.HasSuffix(content, "source = ~/.config/hypr/hyprmoncfg-monitors.conf\n") {
		t.Fatalf("expected our source to be last, got:\n%s", content)
	}
	if !strings.Contains(content, "# Added by hyprmoncfg") {
		t.Fatalf("expected a comment in the config's own syntax, got:\n%s", content)
	}
}

func TestRemoveIncludeUndoesEnsureIncluded(t *testing.T) {
	original := "monitor = eDP-1, preferred, auto, 1\nexec-once = waybar\n"
	path := writeConfig(t, original)
	target := filepath.Join(filepath.Dir(path), "hyprmoncfg-monitors.lua")

	if _, err := EnsureIncluded(path, HyprConfigLua, target); err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}
	if !strings.Contains(readConfig(t, path), "hyprmoncfg") {
		t.Fatal("expected the include to be added first")
	}

	result, err := RemoveInclude(path, HyprConfigLua)
	if err != nil {
		t.Fatalf("RemoveInclude: %v", err)
	}
	if !result.Removed {
		t.Fatal("expected RemoveInclude to report a change")
	}
	if got := readConfig(t, path); got != original {
		t.Fatalf("config not restored:\n%q\nwant\n%q", got, original)
	}
}

func TestRemoveIncludeKeepsEverythingElse(t *testing.T) {
	path := writeConfig(t, "")
	target := filepath.Join(filepath.Dir(path), "hyprmoncfg-monitors.lua")
	if err := os.WriteFile(path, []byte(
		"-- my config\n"+
			"dofile(os.getenv(\"HOME\") .. \"/.config/hypr/other-tool.lua\")\n"+
			includeComment(HyprConfigLua)+"\n"+
			IncludeLine(HyprConfigLua, target)+"\n",
	), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if _, err := RemoveInclude(path, HyprConfigLua); err != nil {
		t.Fatalf("RemoveInclude: %v", err)
	}

	got := readConfig(t, path)
	if strings.Contains(got, "hyprmoncfg") {
		t.Fatalf("hyprmoncfg reference survived removal:\n%s", got)
	}
	// Another tool's dofile also matches "dofile(" and must not be collateral.
	if !strings.Contains(got, "other-tool.lua") || !strings.Contains(got, "-- my config") {
		t.Fatalf("removal took someone else's lines:\n%s", got)
	}
}

func TestRemoveIncludeIsIdempotentAndQuietWhenAbsent(t *testing.T) {
	original := "monitor = eDP-1, preferred, auto, 1\n"
	path := writeConfig(t, original)

	result, err := RemoveInclude(path, HyprConfigLua)
	if err != nil {
		t.Fatalf("RemoveInclude: %v", err)
	}
	if result.Removed {
		t.Fatal("nothing of ours was there, so nothing should be reported removed")
	}
	if got := readConfig(t, path); got != original {
		t.Fatalf("untouched config was rewritten:\n%q", got)
	}
}

func TestRemoveIncludeHandlesLegacyConfigs(t *testing.T) {
	path := writeConfig(t, "monitor = eDP-1, preferred, auto, 1\n")
	target := filepath.Join(filepath.Dir(path), "hyprmoncfg-monitors.conf")

	if _, err := EnsureIncluded(path, HyprConfigLegacy, target); err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}
	result, err := RemoveInclude(path, HyprConfigLegacy)
	if err != nil {
		t.Fatalf("RemoveInclude: %v", err)
	}
	if !result.Removed {
		t.Fatal("expected the legacy source line to be removed")
	}
	if got := readConfig(t, path); strings.Contains(got, "hyprmoncfg") {
		t.Fatalf("legacy include survived:\n%s", got)
	}
}

// A dotfile manager points ~/.config/hypr/hyprland.lua at a file it owns.
// Renaming onto the link would swap it for a plain file of ours, which is
// issue #45.
func TestEnsureIncludedWritesThroughASymlink(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "dotfiles-hyprland.lua")
	if err := os.WriteFile(source, []byte("monitor = eDP-1, preferred, auto, 1\n"), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}
	link := filepath.Join(dir, "hyprland.lua")
	if err := os.Symlink(source, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if _, err := EnsureIncluded(link, HyprConfigLua, filepath.Join(dir, "hyprmoncfg-monitors.lua")); err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}

	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced with a regular file")
	}
	if !strings.Contains(readConfig(t, source), "hyprmoncfg") {
		t.Fatal("the include did not reach the file the symlink points at")
	}
}

func TestRemoveIncludeWritesThroughASymlink(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "dotfiles-hyprland.lua")
	if err := os.WriteFile(source, []byte("monitor = eDP-1, preferred, auto, 1\n"), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}
	link := filepath.Join(dir, "hyprland.lua")
	if err := os.Symlink(source, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := EnsureIncluded(link, HyprConfigLua, filepath.Join(dir, "hyprmoncfg-monitors.lua")); err != nil {
		t.Fatalf("EnsureIncluded: %v", err)
	}

	result, err := RemoveInclude(link, HyprConfigLua)
	if err != nil {
		t.Fatalf("RemoveInclude: %v", err)
	}
	if !result.Removed {
		t.Fatal("expected the include to be removed")
	}

	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced with a regular file")
	}
	if strings.Contains(readConfig(t, source), "hyprmoncfg") {
		t.Fatal("the include survived in the file the symlink points at")
	}
}

// A Nix store target never becomes writable, so every apply would otherwise
// fail on a file that is not hyprmoncfg's to change.
func TestIncludeLeavesAReadOnlyConfigAlone(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "nix-store-hyprland.lua")
	original := "monitor = eDP-1, preferred, auto, 1\n"
	if err := os.WriteFile(source, []byte(original), 0o444); err != nil {
		t.Fatalf("write source: %v", err)
	}
	link := filepath.Join(dir, "hyprland.lua")
	if err := os.Symlink(source, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	result, err := EnsureIncluded(link, HyprConfigLua, filepath.Join(dir, "hyprmoncfg-monitors.lua"))
	if err != nil {
		t.Fatalf("EnsureIncluded should not fail on a read-only config: %v", err)
	}
	if !result.ReadOnly {
		t.Fatal("expected the read-only config to be reported")
	}
	if result.Added || result.MovedLast {
		t.Fatal("nothing should have been written")
	}
	if result.Line == "" {
		t.Fatal("the user needs to be told which line to add")
	}
	if got := readConfig(t, source); got != original {
		t.Fatalf("read-only config was modified:\n%q", got)
	}

	removal, err := RemoveInclude(link, HyprConfigLua)
	if err != nil {
		t.Fatalf("RemoveInclude should not fail on a read-only config: %v", err)
	}
	if !removal.ReadOnly || removal.Removed {
		t.Fatalf("read-only removal = %+v", removal)
	}
}

// A --monitors-conf target without "hyprmoncfg" in its name must not gain
// another include on every apply, and must come back out on hand-back.
func TestIncludeOfACustomTargetStaysSingleAndRemovable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/home/someone/.config")
	original := "monitor = eDP-1, preferred, auto, 1\nsource = ~/.config/hypr/other.conf\n"
	path := writeConfig(t, original)
	target := "/srv/displays/monitors.conf"

	for i := 0; i < 3; i++ {
		if _, err := EnsureIncluded(path, HyprConfigLegacy, target); err != nil {
			t.Fatalf("EnsureIncluded: %v", err)
		}
	}
	content := readConfig(t, path)
	if n := strings.Count(content, "source = "+target); n != 1 {
		t.Fatalf("expected one include, got %d:\n%s", n, content)
	}
	if result, err := EnsureIncluded(path, HyprConfigLegacy, target); err != nil || result.Changed() {
		t.Fatalf("a settled config should be left alone, got %+v, %v", result, err)
	}

	if result, err := RemoveInclude(path, HyprConfigLegacy); err != nil || !result.Removed {
		t.Fatalf("RemoveInclude: %+v, %v", result, err)
	}
	if got := readConfig(t, path); got != original {
		t.Fatalf("config not restored:\n%q\nwant\n%q", got, original)
	}
}
