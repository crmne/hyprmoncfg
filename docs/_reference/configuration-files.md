---
title: Configuration Files
description: Where profiles are stored and what hyprmoncfg writes to Hyprland.
nav_order: 2
---

## Profile storage

Canonical profile JSON files live in:

```
~/.config/hyprmoncfg/profiles/*.json
```

Each profile has a canonical JSON file. The filename is a simplified version of the profile name -- spaces become hyphens, special characters are dropped. For example, a profile named "Home Office" becomes `home-office.json`.

hyprmoncfg also writes generated `home-office.conf` and `home-office.lua` sidecars next to the JSON file. These are fallback exports for people who want to stop using hyprmoncfg but keep the saved layouts as Hyprland config snippets. The JSON remains the source of truth used by hyprmoncfg and `hyprmoncfgd`.

`hyprmoncfgd` also keeps `~/.config/hyprmoncfg/display-fallbacks.json` for displays that need a gentle wake or run below their saved settings because they would not stay on at them (see [the daemon guide](/daemon/#displays-that-wont-stay-on)). It is live state, not a profile. Applying any profile clears the stepped-down settings; deleting the file forgets everything once the daemon restarts.

{% include alert.html type="warning" title="Every Profile File Is A Match Candidate" content="`hyprmoncfgd` scans every `*.json` file in this directory. Old backups, temporary experiments, and duplicate layouts are not ignored just because you forgot about them." %}

Override the storage directory with `--config-dir`:

```bash
hyprmoncfg --config-dir /path/to/profiles
hyprmoncfgd --config-dir /path/to/profiles
```

### What's in a profile

Each profile stores:

- **Monitor outputs**: hardware identity (make, model, serial), resolution, refresh rate, scale, position, transform, VRR mode (`-1` follows the global `misc:vrr`, `0` off, `1` on, `2` fullscreen only, `3` fullscreen games and video), and `rotation_auto` for a built-in panel that turns with the device, whose `transform` is then its upright rotation
- **Workspace settings**: strategy (`manual`, `sequential`, `interleave` or `per_display`), max workspaces, workspaces per display (`slots_per_display`, 1-10, for `per_display`), group size, monitor order, explicit rules

Generated workspace plans support `workspaces.persist_all: true` to keep every
assigned workspace persistent. Omitted or false retains the first-workspace-per-
display default. Each display still has only one default workspace. Manual plans
use each rule's `persistent` flag instead. Both editors expose this as Persistence
on the Workspaces page; no edits to generated files are needed.

On Omarchy, **Move workspace to … monitor** (Super+Shift+Alt+arrow) also moves a
persistent planned workspace, pinning it to its new monitor for the rest of the
session. It does not change the saved profile: the next reload of the generated
file, for example a profile switch, puts the workspace back where the plan says.

Monitors are identified by hardware key (`make|model|serial`), not connector name. This means your profiles survive connector swaps between boots.

### Commands after applying a profile

The profile's **Exec** field runs a command after Hyprland has applied the layout,
and after confirmation for an interactive preview. It receives
`HYPRLAND_INSTANCE_SIGNATURE` for the compositor that applied the profile, even
when the daemon started without a session environment. Put multiple commands in
an executable script and point Exec at that script.

For commands which also need the graphical session's environment, ask Hyprland
to launch them. For example, on Lua-based Hyprland, this Exec value selects the
TV as XWayland's primary output:

```text
hyprctl dispatch 'hl.dsp.exec_cmd("xrandr --output HDMI-A-1 --primary")'
```

On legacy Hyprland, use `hyprctl dispatch exec 'xrandr --output HDMI-A-1 --primary'`.
Install `xrandr` and replace `HDMI-A-1` with the output you want from
`xrandr --query`. Choose it explicitly for each relevant profile; the leftmost,
largest, or first output is not necessarily the one you want to game on.
The recipe uses a connector name, so update it if you move the cable to another
port. It affects XWayland applications which consult the primary flag, not
native Wayland window placement. Some applications need to be restarted.

Hyprland supplies `DISPLAY` to the launched command. Its dispatch acknowledges
the launch, not the eventual `xrandr` result; run the command in a terminal first
to check the output name. This avoids scanning X sockets, and leaves the profile
schema and existing Exec editor unchanged.

## Profile hygiene

If you want predictable daemon behavior, keep this directory curated:

- Create profiles for every real monitor scenario you expect auto-switching to cover
- Keep one profile per real monitor setup you actually want auto-applied
- Delete stale profiles instead of renaming them and leaving them in place
- Store backups somewhere else if you do not want them considered during matching
- Re-save a profile after major hardware changes instead of accumulating near-duplicates

## Hyprland targets

hyprmoncfg writes a file it creates and owns, so it never has to overwrite a config you or your distribution wrote. Default legacy apply target:

```
~/.config/hypr/hyprmoncfg-monitors.conf
```

Default legacy root config used for source verification:

```
~/.config/hypr/hyprland.conf
```

On Hyprland 0.55+, if `~/.config/hypr/hyprland.lua` exists, hyprmoncfg switches to Lua mode and uses:

```
~/.config/hypr/hyprmoncfg-monitors.lua
~/.config/hypr/hyprland.lua
```

If Hyprland 0.55+ is still using `hyprland.conf`, hyprmoncfg stays in legacy mode. When `HYPRLAND_CONFIG` is set, hyprmoncfg uses it as the root config path. An explicit `--hypr-config` takes precedence, and paths ending in `.conf` or `.lua` force the matching format.

Override either path:

```bash
hyprmoncfg --monitors-conf /path/to/monitors.conf --hypr-config /path/to/hyprland.conf
hyprmoncfgd --monitors-conf /path/to/monitors.conf --hypr-config /path/to/hyprland.conf
hyprmoncfg --monitors-conf /path/to/monitors.lua --hypr-config /path/to/hyprland.lua
hyprmoncfgd --monitors-conf /path/to/monitors.lua --hypr-config /path/to/hyprland.lua
```

To configure both binaries once, set the equivalent environment variables:

```bash
export HYPRMONCFG_MONITORS_CONF=/path/to/monitors.conf
export HYPRLAND_CONFIG=/path/to/hyprland.conf
```

Explicit flags take precedence. A systemd-managed daemon must receive these variables through the user manager's environment; restart `hyprmoncfgd` after changing them.

## The include-chain check

hyprmoncfg confirms that Hyprland loads the generated monitor file. This catches a surprisingly common problem: a tool writes a config file that Hyprland never reads, so nothing happens and you're left wondering why.

hyprmoncfg adds the include itself, at the end of your root config, and moves it back to the end if something is appended after it. Loading last is what makes the applied layout final: any monitor rule read afterwards would override it. `hyprmoncfg doctor` reports the current state and `--fix` settles it on demand.

Saved profiles are authoritative for the connected monitor set. When a connected output is absent from the selected profile, the generated file writes an explicit disabled rule for it. This overrides an earlier wildcard such as Omarchy's preferred/automatic monitor default instead of letting that default leave an unwanted display enabled.

The generated file also keeps the rule for an enabled display in the selected profile that is currently disconnected or powered off, addressed by its hardware description. When that display comes back, Hyprland sets its saved mode straight away instead of starting it in a default mode that the next apply then changes. Some displays take several seconds to wake, and a second mode change during that time can knock them off the link again, over and over. Displays that can only be addressed by connector name (duplicate models, a description another connected display shares, or one Hyprland's legacy syntax cannot express), mirrors, and built-in panels are left out, so a rule never lands on a different display plugged into the same port. Workspace rules still only target connected displays.

The Lua include resolves its own path at load time:

```lua
dofile((os.getenv("XDG_CONFIG_HOME") or (os.getenv("HOME") .. "/.config")) .. "/hypr/hyprmoncfg-monitors.lua")
```

so the same config works under a different user, a different home, or a dotfile repo shared between machines. The line is the same whether or not `XDG_CONFIG_HOME` is set where hyprmoncfg runs, so the daemon and a terminal agree on it. An include written by an older version, such as `dofile(os.getenv("HOME") .. "/.config/hypr/hyprmoncfg-monitors.lua")`, is left alone while it still loads the file last. Legacy configs get `source = ~/.config/hypr/hyprmoncfg-monitors.conf`, named from your home directory so it does not depend on `XDG_CONFIG_HOME` either; a target outside your home directory is named by its absolute path. If your Hyprland config is managed by a dotfile tool, keep that line in your source copy so the two do not keep undoing each other.

For Lua configs, hyprmoncfg reloads Hyprland and asks the active Lua state to confirm that the generated monitor file actually ran. If it did not, hyprmoncfg restores the previous file (or removes a newly created one) and reloads again. This works with `require`, `pcall`, `dofile`, custom `package.path` values, and computed include paths because Hyprland loads the real config itself.

If your files live elsewhere, point hyprmoncfg at them with `--monitors-conf` and `--hypr-config`; it will add an include for whatever target you name.

Upgrading from a version that wrote `monitors.conf` or `monitors.lua` needs nothing from you. On the next apply, hyprmoncfg writes its own file, adds the include, and replaces the body of the file it used to generate with a note saying where the rules moved. A `monitors.conf` or `monitors.lua` that hyprmoncfg did not generate is never touched.

## What gets written

When you apply a profile (via TUI, CLI, or daemon), hyprmoncfg writes the active generated monitor file. Legacy configs get `hyprmoncfg-monitors.conf` with either `monitorv2 { }` blocks (Hyprland 0.50+) or legacy `monitor = ` lines, depending on your Hyprland version. Lua configs get `hyprmoncfg-monitors.lua` with `hl.monitor({ ... })` and `hl.workspace_rule({ ... })` calls. Every monitor rule states its VRR mode, including `vrr = 0` for off, because Hyprland otherwise falls back to its global `misc:vrr` setting and a profile set to off could still get VRR.

hyprmoncfg marks generated files with `Generated by hyprmoncfg` on the first line. It fully manages and rewrites a missing target or a target carrying that marker.

An existing file without the marker is treated as user-owned. The TUI and interactive CLI ask before replacing it; the daemon and non-interactive CLI refuse to replace it. To preserve a hand-written `monitors.conf` or `monitors.lua`, select a separate generated target such as `hyprmoncfg-monitors.conf` or `hyprmoncfg-monitors.lua` with `--monitors-conf` (or `HYPRMONCFG_MONITORS_CONF`) and include that file from the Hyprland root config.

Per-profile `*.conf` and `*.lua` files in `~/.config/hyprmoncfg/profiles/` are different: they are exported copies of each saved profile. Applying a profile still regenerates the active target from JSON and the current monitor state so lid handling, duplicate monitor resolution, Hyprland version detection, verification, and rollback keep working.

When a connected built-in panel rotates automatically, the file also sets `input:touchdevice:transform` and `input:tablet:transform` to the panel's current rotation, so the touchscreen and pen turn with it.

hyprmoncfg 1.26.0 and newer also include an Omarchy workspace handoff when the workspace planner is enabled and places at least one numbered workspace. In the same generated Lua file, it disables Omarchy's per-monitor reassignment and restores global number, move, history, and cycling shortcuts. There is no additional include. The block detects Omarchy's workspace module at runtime and does nothing on plain Hyprland or older Omarchy installations without that module. Planner **Off**, or a plan of only named or special workspaces, omits it, so the next reload restores the distribution's workspace behaviour. Use a global workspace bar widget with this mode; Omarchy 4.5 RC2's stock widget still labels workspaces per monitor. Existing windows retain their IDs until explicitly moved.

The generated Lua file also sets `omarchy_monitor_panel_settings = false`, so settings saved in Omarchy's display panel do not override your profile when a monitor is plugged in or Hyprland starts. Edits made in that panel are not lost: while hyprmoncfg manages your monitors, the daemon folds them into the active profile. On Omarchy it also sets `GDK_SCALE` from the lowest active scale and honours Omarchy's Mirror Display toggle while it is on.

`GDK_SCALE` is only written while Hyprland runs with `xwayland:force_zero_scaling` on, which is the state Omarchy's panel scaling sets up: X11 clients then get a 1x screen and scale themselves. With that option off, XWayland gives X11 clients the monitor's own resolution and the compositor scales them, so a global `GDK_SCALE` would be applied a second time and apps that honour it, JavaFX wallets and GTK apps among them, come up magnified on a scaled display. hyprmoncfg leaves the variable alone there, and on an older Hyprland that cannot report the option it keeps writing it as before.

When the file sets `GDK_SCALE`, it also runs `dbus-update-activation-environment --systemd GDK_SCALE=<value>` each time Hyprland loads it. Apps started through systemd or D-Bus activation, such as Omarchy's launcher and `uwsm-app`, then get the new value after a profile switch instead of the one exported at login. Running apps keep the scale they started with until they are restarted.

Do not put unrelated Hyprland settings in that file. Keep blocks like `render`, `cursor`, `misc`, and `env` in other sourced config files.

The file is written atomically (temp file + rename) to prevent partial writes from corrupting your config. Interactive applies keep an in-memory snapshot and restore it on rejection, timeout, interruption, or quit unless you explicitly keep the new configuration.

## Portability

Profile JSON files are portable across machines. The daemon uses hardware identity matching to score profiles, so a profile saved on your desktop will work on your laptop if the same monitors are connected. The generated `.conf` and `.lua` sidecars are useful fallback snippets, but JSON is the portable profile format hyprmoncfg reads.

Add `~/.config/hyprmoncfg` to your dotfile manager to share profiles across all your machines. See the [dotfiles guide](/dotfiles/) for details.
