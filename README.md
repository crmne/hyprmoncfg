<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/images/logotype_dark.svg">
  <img src="docs/assets/images/logotype.svg" alt="hyprmoncfg" height="120">
</picture>

<strong>Create multi-monitor layouts for Hyprland.</strong><br>
Arrange visually. Save each setup. Switch automatically on hotplug and lid events.

Version 1.19 aligns display summaries and profile-command wording
with the Omarchy panel. See the [TUI guide](docs/_guide/tui.md) for hardware details
and the [shared design](DESIGN.md) for accepted presentation conventions and scope.

[![GitHub Release](https://img.shields.io/github/v/release/crmne/hyprmoncfg)](https://github.com/crmne/hyprmoncfg/releases)
[![AUR](https://img.shields.io/aur/version/hyprmoncfg)](https://aur.archlinux.org/packages/hyprmoncfg)
[![CI](https://github.com/crmne/hyprmoncfg/actions/workflows/ci.yml/badge.svg)](https://github.com/crmne/hyprmoncfg/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](https://opensource.org/licenses/MIT)

<a href="https://terminaltrove.com/hyprmoncfg/">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/images/terminal-trove-tool-of-the-week-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/images/terminal-trove-tool-of-the-week-light.svg">
    <img alt="Terminal Trove Tool of the Week" src="docs/assets/images/terminal-trove-tool-of-the-week-light.svg" height="48">
  </picture>
</a>

</div>

Version 1.19 adds independent failed-apply retries, per-output health,
bounded display discovery, visible small-terminal footer actions, workspace
persistence choices in both editors, and opt-in `hyprmoncfgd --power-aware-refresh`
for internal laptop panels. See the [release notes](docs/releases/1.19.0.md) and
daemon guide for highlights, limits, and defaults.

---

hyprmoncfg is a visual multi-monitor layout editor and automatic profile switcher for Hyprland. Drag displays into place, save each setup as a hardware-aware profile, and let the daemon apply the right one when monitors or your laptop lid change.

https://github.com/user-attachments/assets/6591b191-fb10-469a-9668-aaf0a9842204

The film animates a rebuild of the TUI that is checked against real captures, with sample displays. [Download it in full quality](https://github.com/crmne/hyprmoncfg/releases/download/v1.22.0/hyprmoncfg-film.mp4).

![hyprmoncfg 1.22 layout editor](docs/assets/images/screenshots/layout-dark.png)

Actual TUI capture with synthetic display/profile data. See the
[screenshot gallery](https://hyprmoncfg.dev/what-is-hyprmoncfg/#screenshots) for
both themes, workspace planning, and profiles.

## What you get

- **Spatial layout editor**: drag monitors on a canvas and tune mode, scale, VRR, mirror, transform, and position. Enabling or moving a display into occupied space automatically places it at a clear edge instead of blocking the edit. Applying an enable also wakes that display and verifies it is awake
- **Visible off displays** -- select a separate Off row and enable it in the draft; preview before changing the live layout
- **Named profiles** -- save setups like `desk`, `conference`, or `home-office`
- **Hardware-identity matching** -- profiles follow monitor make, model, and serial instead of unstable connector names
- **Hotplug and lid-aware daemon** -- apply the right profile automatically when monitors change or the laptop lid closes
- **Workspace planner** -- assign workspaces across monitors with sequential, interleave, or manual strategies, or give every monitor up to ten workspaces of its own with Per display, as Omarchy does, on any distribution
- **Omarchy global workspaces**: hyprmoncfg 1.26.0 and newer keep enabled workspace plans in control of numbering and shortcuts through the existing generated Lua file. Pair with the optional [Global Workspaces widget](https://github.com/crmne/omarchy-global-workspaces); see [compatibility and delegation](docs/_guide/omarchy.md#omarchy-45-per-monitor-workspaces)
- **Spatial workspace navigation (development)**: [hyprmoncfg Workspaces](https://github.com/crmne/omarchy-hyprmoncfg-workspaces) groups workspaces by display and opens a spatial overview. The daemon supplies the plan; the widget switches directly through Hyprland, including while the daemon reconnects.
- **Safe apply with revert** -- reload Hyprland, verify the result, and revert unless you confirm
- **One-writer IPC** -- once the daemon owns the writer lock and serves IPC, the TUI, CLI, and desktop panels send changes through it instead of racing over config files
- **Include-chain verification** -- refuse to write generated monitor config that Hyprland is not reading
- **Hyprland 0.55 Lua config support** -- write Lua automatically when `hyprland.lua` is active, while preserving legacy `.conf` setups
- **One hard runtime dependency** -- Hyprland; UPower is optional for immediate lid events

## Install

Ubuntu, Fedora, openSUSE and Arch, Omarchy included:

```bash
curl -fsSL https://hyprmoncfg.dev/install | sh
```

It adds the signed [pkgs.plenty.is](https://pkgs.plenty.is) repository to apt,
dnf, zypper or pacman and installs the `hyprmoncfg` package, so updates come with
the rest of the system. On Arch it replaces an AUR build of hyprmoncfg, and on
Omarchy it also adds the [hyprmoncfg panel](https://github.com/crmne/omarchy-hyprmoncfg)
to the bar, then asks whether to use the panel and
[hyprmoncfg Workspaces](https://github.com/crmne/omarchy-hyprmoncfg-workspaces) in
place of Omarchy's Display and Workspaces widgets, which don't follow hyprmoncfg's
workspace plan and profiles (`--widgets=hyprmoncfg` or `--widgets=omarchy` answers
ahead). It installs nothing where the distribution has no
Hyprland package (Debian 12 and 13, Ubuntu 24.04, openSUSE Leap); Fedora gets
Hyprland from a COPR such as `sdegler/hyprland`, so add that first. Add
`--dry-run` after `sh -s --` to see the commands first.

To add the repository by hand on Fedora:

```bash
sudo curl -fsSL https://pkgs.plenty.is/rpm/plenty.repo -o /etc/yum.repos.d/plenty.repo
sudo dnf install hyprmoncfg
```

The steps for apt, zypper and pacman are on [pkgs.plenty.is](https://pkgs.plenty.is).

From the AUR:

```bash
yay -S hyprmoncfg-bin
# or
yay -S hyprmoncfg-git
```

The AUR's `hyprmoncfg` is a source package with the same name as the
repository's. With both configured, pacman prefers the repository, and AUR
helpers upgrade only packages they installed.

If a source-package upgrade fails with `Permission denied` while removing
`src/go-mod`, see [recovering an AUR upgrade blocked by an old Go cache](PACKAGING.md#recovering-an-aur-upgrade-blocked-by-an-old-go-cache).

Nix / NixOS:

```bash
nix run nixpkgs#hyprmoncfg
nix profile install nixpkgs#hyprmoncfg
```

Gentoo GURU:

```bash
sudo eselect repository enable guru
sudo emaint sync -r guru
sudo emerge gui-apps/hyprmoncfg
```

Void Linux, via the unofficial [Blackhole-vl](https://github.com/Event-Horizon-VL/blackhole-vl) repo:

```bash
printf 'repository=https://mirror.black-hole.dev/%s/\n' "$(uname -m)" | sudo tee /etc/xbps.d/00-repository-blackhole.conf
sudo xbps-install -S
sudo xbps-install -S hyprland hyprmoncfg
```

Build from source:

```bash
git clone https://github.com/crmne/hyprmoncfg.git
cd hyprmoncfg
go build -o bin/hyprmoncfg  ./cmd/hyprmoncfg
go build -o bin/hyprmoncfgd ./cmd/hyprmoncfgd
install -Dm755 bin/hyprmoncfg  ~/.local/bin/hyprmoncfg
install -Dm755 bin/hyprmoncfgd ~/.local/bin/hyprmoncfgd
```

[`native-packages.yaml`](native-packages.yaml) declares binary packages, AUR
recipes, and downstream repositories; native recipes live in [`packaging/`](packaging/).
Install the shared CLI with `gem install native-packages --version 0.14.1`, build
packages and AUR recipes with `native-packages build --release v<version>`, and track
destinations with `native-packages status`. The other distributions' source recipes use
`ruby scripts/package_sources.rb prepare <version>`.
See [PACKAGING.md](PACKAGING.md) for staging, publishing, and release automation.

## Configure Hyprland

hyprmoncfg writes `~/.config/hypr/hyprmoncfg-monitors.lua` (or `.conf` on legacy configs), a file it creates and owns, and adds one line at the end of your root Hyprland config to load it. Loading last is what makes an applied layout final: any monitor rule read afterwards would override it. Your own `monitors.conf` or `monitors.lua` is never replaced. Run `hyprmoncfg doctor` to check the load order at any time.

## Create your first profile

```bash
hyprmoncfg
```

Drag monitors into place, press `s`, type a profile name like `desk`, and press `Enter`.

Apply it later from the CLI:

```bash
hyprmoncfg apply desk
```

It asks you to keep the layout and reverts it if you don't, so run it in a terminal. From a script, pass `--confirm-timeout 0` to apply without asking.

## Enable automatic switching

pkgs.plenty.is, the AUR, Nixpkgs, and Gentoo GURU:

```bash
systemctl --user daemon-reload
systemctl --user enable --now hyprmoncfgd
```

Void Linux with Blackhole-vl:

```text
exec-once = hyprmoncfgd
```

Manual install:

```bash
mkdir -p ~/.config/systemd/user
cp packaging/systemd/hyprmoncfgd.local.service ~/.config/systemd/user/hyprmoncfgd.service
systemctl --user daemon-reload
systemctl --user enable --now hyprmoncfgd
```

The daemon scores profiles in `~/.config/hyprmoncfg/profiles/` against the connected displays. A partial match can provide the base for a temporary extended layout without changing the saved profile. Unfamiliar displays are added unless the profile explicitly sets `disable_unknown_outputs: true`; deliberately disabled known displays remain off. Another unit of a saved monitor model (a hot desk) takes the saved monitor's place when no profile knows it by serial, without the saved unit's ICC or HDR calibration. Missing saved displays are allowed for undocking. Delete throwaway profiles before relying on automatic switching.

When no profile matches, automatic setup retains a usable existing layout,
including portrait rotation and the current resolution. A rejected automatic
apply that rolls back to usable displays is paused instead of repeatedly
flipping modes. Edit the profile, run `hyprmoncfg manage`, or turn automatic
profile selection on to retry; modeless
outputs retain automatic recovery. See [daemon behavior](docs/_guide/daemon.md).

When recovery has lowered a display's refresh or VRR, it tries the saved settings
again after the display reports a usable mode for ten seconds. Failed attempts return to the fallback and wait twice as long
before the next try, up to five minutes, with only one apply in flight. Saved
profiles remain unchanged.
Known wake-sensitive displays get their 60 Hz wake rule even when all monitors
are unplugged, ready for the next connection's first modeset.
With aquamarine 0.15.0, a monitor that comes back can get stuck at `0x0`
because the kernel still drives the display pipe of one that disconnected. The
daemon recognises that and switches to another console and back, which clears
it. See [displays stuck without a mode](docs/_guide/daemon.md#displays-stuck-without-a-mode).

On 2-in-1 laptops and tablets, a built-in panel set to rotate automatically
turns with the device, with monitors beside it, touch and pen following, and a
rotation lock. Fixed built-in-panel rotations keep touch aligned too;
`hyprmoncfg rotation calibrate` sets the sensor's upright position independently
of the panel mounting. Auto pauses during previews until Keep. See [2-in-1s and tablets](docs/_guide/two-in-one.md).

A display that comes back shows the workspace it showed before it turned off,
when the profile plans workspaces. See [workspaces when a display comes back](docs/_guide/daemon.md#workspaces-when-a-display-comes-back).

When a dock is still connecting, monitor and workspace reads have short deadlines and desktop clients can show a connecting state while retrying. Unique hardware identities skip DRM connector probing; ambiguous identities use one shared probe with bounded waiting. See [daemon behavior](https://hyprmoncfg.dev/daemon/) and the [editor IPC reference](https://hyprmoncfg.dev/ipc/) for the matching and snapshot contracts.

Newly connected displays extend the matching layout to the right, touching its rightmost display. Automatically extended layouts appear as unsaved drafts in the editor and panel; save one to name and reuse it. Workspace planning follows the profile's settings, or defaults to sequential groups of three across nine workspaces when planning was disabled. In the TUI, press `U` to toggle disabling displays outside the profile, then save. The corresponding profile JSON setting is `disable_unknown_outputs` (default `false`). Displays explicitly saved as disabled stay disabled.

On Omarchy versions that launch `omarchy-hyprland-monitor-watch`, `hyprmoncfgd` stops that exact transient user scope while it owns monitor profiles and restores the watcher when the daemon exits during a live Hyprland session. Generated configuration used without the daemon cannot provide this runtime ownership; static-config users must disable the Omarchy watcher separately.

Omarchy's lock/wake script reads `~/.config/hypr/monitors.lua` directly, before its remembered scale. To prevent it from resetting the laptop's scale and position, hyprmoncfg keeps a marked, connector-specific wake rule at the top of that file, alongside Omarchy's remembered scale. Your existing rules and defaults stay intact. Canceling a preview restores the previous wake settings; turning management off removes the marked block. Read-only dotfiles are left alone with a diagnostic. Omarchy still controls lid recovery and uses its preferred mode when re-enabling an entirely disabled panel; hyprmoncfg then restores the full profile.

Once the daemon acquires the per-session writer lock, it starts serving IPC as the canonical monitor-config writer. If another writer holds the lock, the daemon waits; its IPC is unavailable until it acquires ownership. The TUI, CLI, and desktop integrations use its versioned Unix-socket IPC; when it is absent, the TUI and CLI keep working through the same core engine in direct mode. A profile selected interactively stays selected until the next monitor hotplug or lid change, when automatic matching resumes.

## Omarchy Quattro panel

On Omarchy Quattro, [hyprmoncfg: Multi-Monitor Manager for Omarchy](https://omarchyplugins.com/plugin.html?id=crmne.hyprmoncfg) lets you create multi-monitor layouts for Hyprland in a visual editor and switch them automatically on hotplug and lid events. The panel shows your live layout and active profile right in the bar:

![hyprmoncfg panel for Omarchy Quattro](https://raw.githubusercontent.com/crmne/omarchy-hyprmoncfg/main/preview.png)

Get it from the [Omarchy Plugins marketplace](https://omarchyplugins.com/plugin.html?id=crmne.hyprmoncfg), or install it directly:

```bash
omarchy plugin add https://github.com/crmne/omarchy-hyprmoncfg.git --enable
```

If hyprmoncfg is not installed yet, open the panel and choose **Install hyprmoncfg**. It installs the stable AUR package, starts the daemon, and opens the layout editor so you can arrange and save your first profile. See the [Omarchy Quattro panel guide](https://hyprmoncfg.dev/omarchy/) for the full workflow.

## Screenshots

hyprmoncfg adapts to your theme. Here are some examples:

| Layout editor | Save dialog |
| --- | --- |
| ![Layout editor](docs/assets/images/screenshots/layout-dark.png) | ![Save profile dialog](docs/assets/images/screenshots/save-profile-dark.png) |

## Why it exists

Configuring monitors in Hyprland means writing `monitor=` lines by hand. A 4K display at 1.33333x scale is effectively 2880x1620 pixels, so the monitor next to it needs to start at x=2880. Vertically centering a 1080p panel against it means doing division in your head, reloading, noticing the layout is wrong, and editing again.

It gets worse when setups change:

- **No visual editor.** You write `monitor=` lines by hand and hope the coordinates are right.
- **No profiles.** Desk, projector, travel, and docked setups all need different layouts.
- **No automatic switching.** Hotplug a monitor and Hyprland guesses again.
- **Connector names are unstable.** `DP-1` and `DP-2` can swap between boots.
- **Some tools pull in too much.** Python, GTK, and GObject introspection are a lot of stack just to move a rectangle.

## How it works

hyprmoncfg ships two binaries:

| | |
|---|---|
| `hyprmoncfg` | TUI + CLI for layout editing, profile management, and workspace planning |
| `hyprmoncfgd` | Background daemon that auto-applies the best matching profile on hotplug and lid changes |

Both use the same apply engine:

```bash
write monitors.conf -> reload Hyprland -> verify live state -> confirm or revert
```

There is no separate best-effort daemon path. If the TUI can apply a profile correctly, the daemon uses the same machinery.

## Dotfiles integration

Profiles live in `~/.config/hyprmoncfg/profiles/`. Each profile has a canonical JSON file plus generated `.conf` and `.lua` sidecars you can keep as plain Hyprland snippets if you stop using hyprmoncfg. Add the directory to your dotfile manager and your layouts roam across every machine you own.

With [chezmoi](https://www.chezmoi.io/):

```bash
chezmoi add ~/.config/hyprmoncfg
```

Now your desk at home, your laptop on the road, and your Raspberry Pi in the closet all share the same profile library. The daemon picks the right one based on what's actually plugged in.

You don't commit the generated `~/.config/hypr/hyprmoncfg-monitors.{conf,lua}`. You commit your profiles. The tool writes the generated monitor config for you.

## How it compares

| | hyprmoncfg | Monique | HyprDynamicMonitors | HyprMon | nwg-displays | kanshi |
|---|---|---|---|---|---|---|
| GUI or TUI | TUI | GUI | TUI | TUI | GUI | CLI |
| Spatial layout editor | Yes | Yes | Partial | Yes | Yes | No |
| Drag-and-drop | Yes | Yes | No | Yes | Yes | No |
| Snapping | Yes | Not documented | No | Yes | Yes | No |
| Profiles | Yes | Yes | Yes | Yes | No | Yes |
| Auto-switching daemon | Yes | Yes | Yes | No (roadmap) | No | Yes |
| Workspace planning | Yes | Yes | No | No | Basic | No |
| Mirror support | Yes | Yes | Yes | Yes | Yes | No |
| Safe apply with revert | Yes | Yes | No | Partial (manual rollback) | No | No |
| Hyprland 0.55 Lua config | Yes | No | No | No | Yes | N/A |
| Include-chain verification | Yes | No | No | No | No | No |
| Additional runtime dependencies | None | Python + GTK4 + libadwaita | UPower, D-Bus | None | Python + GTK3 | None |

## Docs

Full documentation at **[hyprmoncfg.dev](https://hyprmoncfg.dev)**.

## Development

Read [DESIGN.md](DESIGN.md) for the proposed shared daemon, TUI, and Omarchy-panel
direction and the [dated baseline review](docs/design-review-2026-09-22.md) for
release evidence and outstanding work. Proposed capabilities are not shipped features.

Install the pre-commit hook to run the CI checks before each commit (through [Takt](https://takt.now) when it is installed):

```bash
ln -sf "$(pwd)/scripts/pre-commit" .git/hooks/pre-commit
```

The hook runs `go mod tidy`, `go vet`, `go test`, and `go build`.

Regenerate demo videos and screenshots:

```bash
./scripts/capture_media.sh
```

The media scripts use the installed `hyprmoncfg` from `PATH`.

Regenerate only the GIF and MP4 demo:

```bash
./scripts/capture_demo.sh
```

Regenerate only screenshots:

```bash
./scripts/capture_screenshots.sh
```

## License

MIT
