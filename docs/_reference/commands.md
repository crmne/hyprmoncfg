---
title: Commands and Flags
description: Complete CLI and daemon command reference.
nav_order: 1
---

## `hyprmoncfg`

Running `hyprmoncfg` with no arguments opens the TUI.

### Commands

| Command | Description |
|---------|-------------|
| `hyprmoncfg` | Open the TUI |
| `hyprmoncfg tui` | Open the TUI (explicit) |
| `hyprmoncfg monitors` | List connected monitors with hardware details |
| `hyprmoncfg profiles` | List saved profiles |
| `hyprmoncfg status` | Show the active profile, daemon state, and connected displays, naming any enabled display without a usable mode and any the daemon runs below its saved settings |
| `hyprmoncfg status --json` | Print the stable status schema as JSON |
| `hyprmoncfg save <name>` | Save current monitor state as a named profile |
| `hyprmoncfg apply <name>` | Apply a saved profile |
| `hyprmoncfg delete <name>` | Delete a saved profile |
| `hyprmoncfg rename <old> <new>` | Rename a saved profile and its generated files. Fails if `<new>` is taken, during a preview, or for the profile `hyprmoncfgd --profile` is forced to. Applies nothing and runs no post-apply command |
| `hyprmoncfg rotation` | Show automatic rotation of built-in panels: following the sensor, paused while folded as a laptop, or locked |
| `hyprmoncfg rotation lock\|unlock\|toggle` | Hold the current rotation, follow the device again, or switch between the two. Needs hyprmoncfgd |
| `hyprmoncfg rotation calibrate` | Treat the current sensor reading as upright and unlock rotation. Hold the device upright first; requires daemon calibration support and no active preview. Also `C` in the TUI |
| `hyprmoncfg rotation direction normal\|reversed` | Turn panels the other way, for a device whose sensor reports the opposite direction. Needs hyprmoncfgd |
| `hyprmoncfg workspace focus\|move\|move-silent <1-10>` | Go to, move the focused window to, or send it without following to that workspace of the focused display, for the Per display workspace strategy. hyprmoncfg binds `Super` and `Super + Shift` with a number to the first two itself |
| `hyprmoncfg scale up\|down\|<scale>` | Step the focused display through 1x, 1.25x, 1.6x, 2x, 3x and 4x, or set the scale given, snapped to a sharp one. Applies at once and saves to the profile in use; a layout no profile matches is only applied. On Omarchy, `Super + /` and `Super + Alt + /` run it. Needs hyprmoncfgd |
| `hyprmoncfg doctor` | Check that Hyprland loads hyprmoncfg's monitor config last |
| `hyprmoncfg doctor --fix` | Add or move that include to the end of the Hyprland config |
| `hyprmoncfg version` | Print build metadata |

### Common flags

| Flag | Description |
|------|-------------|
| `--config-dir <path>` | Override the profile storage directory (default: `~/.config/hyprmoncfg`) |
| `--monitors-conf <path>` | Override `HYPRMONCFG_MONITORS_CONF` and the default generated monitor config path |
| `--hypr-config <path>` | Override `HYPRLAND_CONFIG` and the default root config path (`.conf` or `.lua`) |

### Environment variables

Both `hyprmoncfg` and `hyprmoncfgd` use these variables when the corresponding flag is not provided:

| Variable | Description |
|----------|-------------|
| `HYPRMONCFG_MONITORS_CONF` | Generated monitor config path to write and reload |
| `HYPRLAND_CONFIG` | Hyprland root config path used for include verification |

### Apply flags

| Flag | Description |
|------|-------------|
| `--confirm-timeout <seconds>` | Seconds to wait for confirmation before reverting (default: 30) |
| `--confirm-timeout 0` | Disable the revert timer entirely |

Confirmation reads your answer from the terminal. Without one, such as from a script or an agent's shell, `apply` stops before changing anything and asks you to rerun it in a terminal or pass `--confirm-timeout 0`.

## `hyprmoncfgd`

The daemon. Runs in the foreground by default.

### Commands

| Command | Description |
|---------|-------------|
| `hyprmoncfgd` | Start the daemon |
| `hyprmoncfgd version` | Print build metadata |

### Daemon flags

| Flag | Description |
|------|-------------|
| `--config-dir <path>` | Override the profile storage directory |
| `--monitors-conf <path>` | Override `HYPRMONCFG_MONITORS_CONF` and the default generated monitor config path |
| `--hypr-config <path>` | Override `HYPRLAND_CONFIG` and the default root config path (`.conf` or `.lua`) |
| `--profile <name>` | Force a specific profile instead of auto-matching |
| `--debounce <duration>` | Delay before applying after a monitor or lid event (default: 1200ms) |
| `--wake-settle <duration>` | Quiet period after displays wake before reconciling monitor changes (default: 2s) |
| `--poll-interval <duration>` | Polling frequency for monitor fallback checks (default: 5s) |
| `--lid-poll-interval <duration>` | Polling frequency for lid-state fallback checks (default: 1s) |
| `--quiet` | Suppress log output |

## Automatic reconciliation

Automatic matching preserves a complete saved layout already on screen before
falling back to hardware scores. It keeps that choice until the hardware or lid
changes. After applying, it tracks the requested configuration and its resolved
state: VRR activity, equivalent buffer
formats, and rounded scale readbacks do not cause another reload. Changes to the
saved configuration (including config-only settings), layout, or workspace rules
still require reconciliation. These checks do not extend the wake delay.

When a reconciliation would write a generated config identical to the one on
disk, the displays already match the profile, and neither the root include nor
Omarchy's laptop display flag changes, hyprmoncfg skips the write and the
Hyprland reload. Workspace placement and the Post-apply command still run. A
lock screen waking with the displays then is not held up by a reload, and binds
added at runtime survive it.

When extending a profile, displays Hyprland reports as active headless outputs keep their current resolution and refresh rate.

## Profile priority

Use `hyprmoncfg priority Desk 5` to favor Desk when hardware scores tie.
Values range from -100 to 100. For negative values use `hyprmoncfg priority -- Desk -5`.
Changing priority leaves the current layout in place. The next automatic
selection uses it. Set it to 0 to restore the default.

## Exit behavior

- CLI commands exit non-zero on Hyprland query failures, invalid layouts, missing profiles, or generated-config verification failures.
- Legacy include-chain failures are reported before writing. For Lua configs, `apply` reloads Hyprland and asks the active Lua state to confirm that the generated monitor file actually ran. It restores the previous file if it did not.
- The daemon exits cleanly on `SIGINT` or `SIGTERM`.
- Only one monitor writer can run per user session. If the daemon owns the writer lock, the TUI and mutating CLI commands use its IPC socket automatically.
