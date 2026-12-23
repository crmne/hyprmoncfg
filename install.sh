#!/bin/sh
# Install hyprmoncfg with the system's package manager.
#
#   curl -fsSL https://hyprmoncfg.dev/install | sh
#   curl -fsSL https://hyprmoncfg.dev/install | sh -s -- --dry-run   # print the commands, run none
#
# Adds the signed "plenty" package repository at pkgs.plenty.is to apt
# (Debian, Ubuntu and their derivatives), dnf (Fedora, RHEL and its
# rebuilds), zypper (openSUSE) or pacman (Arch, Manjaro, Omarchy), and
# installs the hyprmoncfg package. Updates then come with the system's.
# NixOS, Gentoo and Void have packages of their own; the installer says
# which, and installs nothing there. Where the distribution has no Hyprland
# package (Debian 12 and 13, Ubuntu 24.04, openSUSE Leap, Fedora without a
# Hyprland COPR) it stops before changing anything.
#
# It never turns on the daemon: that is per user, so the last lines say
# how to start it.
#
# For tests: HYPRMONCFG_PKGS_URL is another package repository, signed by
# the same key; HYPRMONCFG_OS_RELEASE reads another os-release file.
#
# Everything runs from main, called on the last line: a download cut short
# defines nothing it runs, and any step that fails stops the installer with
# a non-zero exit.
set -eu

# The package repository shared by Plenty's apps: one prefix for each
# package manager, and the fingerprint of the key that signs it.
PKGS_URL="${HYPRMONCFG_PKGS_URL:-https://pkgs.plenty.is}"
APT_PREFIX=apt
RPM_PREFIX=rpm
ARCH_PREFIX=arch
REPO_NAME=plenty
KEY_FINGERPRINT=B0B95BF2B3E883399AD408210F7B5D50F63E25E8
PACKAGE=hyprmoncfg

GUIDE=https://hyprmoncfg.dev/getting-started/
ISSUES=https://github.com/crmne/hyprmoncfg/issues

paint() {
  if [ -n "$COLOR" ]; then printf '\033[%sm%s\033[0m' "$1" "$2"; else printf %s "$2"; fi
}
say() { printf '%s\n' "$*"; }
ok() { say "$(paint 32 ✓) $*"; }
die() {
  say "$(paint 31 "hyprmoncfg install: $1")" >&2
  shift
  for line in "$@"; do say "$line" >&2; done
  exit 1
}
show() { say "$(paint 2 "+ $*")"; }

run() {
  show "$*"
  [ -n "$DRY_RUN" ] || "$@"
}

# quiet runs chatty commands (package managers): their output shows only
# when they fail. sudo still asks for a password on the terminal.
quiet() {
  show "$*"
  [ -z "$DRY_RUN" ] || return 0
  if ! "$@" >"$WORK/log" 2>&1; then
    cat "$WORK/log" >&2
    die "this step failed: $*" "Its output is above. Nothing after it ran; run the installer again once it's fixed."
  fi
}

put_file() {
  if [ -n "$DRY_RUN" ]; then
    show "write $1:"
    sed 's/^/    /' | while IFS= read -r line; do say "$(paint 2 "$line")"; done
    return 0
  fi
  cat >"$WORK/file"
  run $SUDO install -m 0644 "$WORK/file" "$1"
}

fetch() { curl -fsSL "$1" -o "$2"; }

# check_key refuses a key whose primary key isn't the pinned one, or that
# holds more than one key, before anything trusts it.
check_key() {
  [ -n "$DRY_RUN" ] && { show "check that the key's fingerprint is $KEY_FINGERPRINT"; return 0; }
  command -v gpg >/dev/null 2>&1 || die "gpg is needed to check the repository's signing key, and isn't installed."
  mkdir -p -m 700 "$WORK/gnupg"
  fprs=$(gpg --homedir "$WORK/gnupg" --batch --show-keys --with-colons "$1" 2>/dev/null |
    sed -n '/^pub:/{n;s/^fpr:\{9\}\([^:]*\):.*/\1/p;}')
  if [ "$fprs" != "$KEY_FINGERPRINT" ]; then
    die "the signing key at $2 isn't the one hyprmoncfg expects." \
      "Expected $KEY_FINGERPRINT, got ${fprs:-no key}. Nothing was trusted or installed." \
      "Report it at $ISSUES."
  fi
}

get_key() {
  show "curl -fsSL $1 -o $WORK/key"
  if [ -z "$DRY_RUN" ] && ! fetch "$1" "$WORK/key"; then
    die "couldn't download the signing key from $1." "Nothing was installed. Try again in a moment."
  fi
  check_key "$WORK/key" "$1"
}

added() {
  [ -n "$DRY_RUN" ] || ok "Added $PKGS_URL, its signing key checked ($(printf %s "$KEY_FINGERPRINT" | cut -c1-4)...$(printf %s "$KEY_FINGERPRINT" | cut -c37-40))"
}

os_release() {
  file="${HYPRMONCFG_OS_RELEASE:-/etc/os-release}"
  [ -f "$file" ] || file=/usr/lib/os-release
  ID="" ID_LIKE="" PRETTY_NAME=""
  [ -f "$file" ] || return 0
  ID=$(sed -n 's/^ID=//p' "$file" | tr -d '"' | head -n 1)
  ID_LIKE=$(sed -n 's/^ID_LIKE=//p' "$file" | tr -d '"' | head -n 1)
  PRETTY_NAME=$(sed -n 's/^PRETTY_NAME=//p' "$file" | tr -d '"' | head -n 1)
}

package_manager() {
  ids=" $ID $ID_LIKE "
  case "$ids" in
    *" steamos "*) return 0 ;;
  esac
  case "$ids" in
    *" debian "* | *" ubuntu "*) echo apt ;;
    *" fedora "* | *" rhel "* | *" centos "* | *" rocky "* | *" almalinux "* | *" ol "* | *" amzn "*) echo dnf ;;
    *" arch "*) echo pacman ;;
    *" suse "* | *" opensuse "* | *" opensuse-"*) echo zypper ;;
  esac
  return 0
}

# own_package points distributions that package hyprmoncfg themselves at
# their package, and stops.
own_package() {
  case " $ID $ID_LIKE " in
    *" nixos "*)
      die "on NixOS, install hyprmoncfg from nixpkgs; nothing was installed." \
        "  nix profile install nixpkgs#hyprmoncfg" \
        "or add hyprmoncfg to environment.systemPackages. More: $GUIDE#nix--nixos" ;;
    *" gentoo "*)
      die "on Gentoo, install hyprmoncfg from GURU; nothing was installed." \
        "  sudo eselect repository enable guru && sudo emaint sync -r guru && sudo emerge gui-apps/hyprmoncfg" \
        "More: $GUIDE#gentoo-guru" ;;
    *" void "*)
      die "on Void, install hyprmoncfg from the Blackhole-vl repository; nothing was installed." \
        "Its steps are at $GUIDE#void-linux" ;;
  esac
}

refuse_linux() {
  die "hyprmoncfg has no package for ${PRETTY_NAME:-${ID:-this Linux}} here, so nothing was installed." \
    "The installer covers Debian, Ubuntu, Fedora, RHEL, openSUSE and Arch Linux, and the distributions built on them." \
    "" \
    "Other ways to install it, including from source: $GUIDE"
}

# no_hyprland stops before anything changes where the distribution doesn't
# package Hyprland, which hyprmoncfg depends on.
no_hyprland() {
  die "${PRETTY_NAME:-$ID} doesn't package $1, which hyprmoncfg needs, so nothing was installed." \
    "Ubuntu 25.04 and newer, openSUSE Tumbleweed and Arch do. Other ways to install it: $GUIDE"
}

install_apt() {
  quiet $SUDO apt-get update
  if [ -z "$DRY_RUN" ]; then
    for dep in hyprland xdg-terminal-exec; do
      apt-cache policy "$dep" 2>/dev/null | grep -q 'Candidate: [0-9]' || no_hyprland "$dep"
    done
  fi
  if ! command -v gpg >/dev/null 2>&1; then
    quiet $SUDO env DEBIAN_FRONTEND=noninteractive apt-get install -y gpg
  fi
  keyring=/etc/apt/keyrings/$REPO_NAME.gpg
  get_key "$PKGS_URL/$APT_PREFIX/$REPO_NAME.gpg"
  run $SUDO install -d -m 0755 /etc/apt/keyrings
  run $SUDO install -m 0644 "$WORK/key" "$keyring"
  put_file /etc/apt/sources.list.d/$REPO_NAME.sources <<EOF
Types: deb
URIs: $PKGS_URL/$APT_PREFIX
Suites: stable
Components: main
Signed-By: $keyring
EOF
  added
  quiet $SUDO apt-get update
  quiet $SUDO env DEBIAN_FRONTEND=noninteractive apt-get install -y $PACKAGE
}

install_dnf() {
  repo_url="$PKGS_URL/$RPM_PREFIX/$REPO_NAME.repo"
  key_file=/etc/pki/rpm-gpg/RPM-GPG-KEY-$REPO_NAME
  if [ -z "$DRY_RUN" ] && [ -z "$(dnf -q repoquery --whatprovides hyprland 2>/dev/null)" ] && ! rpm -q --whatprovides hyprland >/dev/null 2>&1; then
    die "${PRETTY_NAME:-$ID} has no Hyprland package yet, which hyprmoncfg needs, so nothing was installed." \
      "Fedora doesn't ship Hyprland; add a COPR that does, such as sdegler/hyprland, then run this again:" \
      "  sudo dnf copr enable sdegler/hyprland"
  fi
  show "curl -fsSL $repo_url -o $WORK/$REPO_NAME.repo"
  if [ -z "$DRY_RUN" ]; then
    fetch "$repo_url" "$WORK/$REPO_NAME.repo" || die "couldn't download $repo_url." "Nothing was installed. Try again in a moment."
    grep -q '^repo_gpgcheck *= *1' "$WORK/$REPO_NAME.repo" ||
      die "$repo_url doesn't check the repository's signature (repo_gpgcheck=1), so hyprmoncfg won't add it. Nothing was installed." \
        "Report it at $ISSUES."
  fi
  # dnf trusts only the key checked here, from a local file.
  get_key "$PKGS_URL/$RPM_PREFIX/$REPO_NAME.asc"
  run $SUDO install -d -m 0755 /etc/pki/rpm-gpg
  run $SUDO install -m 0644 "$WORK/key" "$key_file"
  show "point $REPO_NAME.repo's gpgkey at file://$key_file"
  [ -n "$DRY_RUN" ] || sed -i.bak "s|^gpgkey *=.*|gpgkey=file://$key_file|" "$WORK/$REPO_NAME.repo"
  run $SUDO install -m 0644 "$WORK/$REPO_NAME.repo" /etc/yum.repos.d/$REPO_NAME.repo
  added
  # dnf install leaves an installed package at its version, so running the
  # installer again to update it takes an upgrade too. The repositories'
  # lists are read again once, for both.
  quiet $SUDO dnf install -y --refresh $PACKAGE
  quiet $SUDO dnf upgrade -y $PACKAGE
}

install_zypper() {
  if [ -z "$DRY_RUN" ]; then
    zypper --non-interactive --quiet search --match-exact hyprland >/dev/null 2>&1 || no_hyprland hyprland
  fi
  get_key "$PKGS_URL/$RPM_PREFIX/$REPO_NAME.asc"
  run $SUDO rpm --import "$WORK/key"
  if [ -n "$DRY_RUN" ] || ! zypper --non-interactive repos "$REPO_NAME" >/dev/null 2>&1; then
    quiet $SUDO zypper --non-interactive addrepo --refresh --gpgcheck-allow-unsigned-package "$PKGS_URL/$RPM_PREFIX" "$REPO_NAME"
  fi
  added
  quiet $SUDO zypper --non-interactive install $PACKAGE
}

# on_omarchy says whether this Arch is Omarchy, which wants every system
# upgrade to go through omarchy update and refuses pacman -Syu.
on_omarchy() {
  [ -e /usr/bin/omarchy-update-pacman-guard ] && return 0
  pacman -Qq omarchy omarchy-dev 2>/dev/null | grep -q .
}

install_pacman() {
  # An AUR build already here (hyprmoncfg-bin, hyprmoncfg-git, or the
  # source package built locally) is replaced by the repository's package,
  # which then updates with the system. Profiles live in the home directory
  # and stay as they are.
  aur=$(pacman -Qq hyprmoncfg-bin hyprmoncfg-git 2>/dev/null | head -n 1 || true)
  if [ -z "$aur" ] && pacman -Qq "$PACKAGE" >/dev/null 2>&1 &&
    ! pacman -Qi "$PACKAGE" 2>/dev/null | grep -q '^Validated By.*Signature'; then
    aur=$PACKAGE
  fi
  get_key "$PKGS_URL/$ARCH_PREFIX/$REPO_NAME.asc"
  quiet $SUDO pacman-key --init
  quiet $SUDO pacman-key --add "$WORK/key"
  quiet $SUDO pacman-key --lsign-key "$KEY_FINGERPRINT"
  if ! grep -qxF "[$REPO_NAME]" /etc/pacman.conf 2>/dev/null; then
    show "append to /etc/pacman.conf:"
    section=$(printf '\n[%s]\nSigLevel = Required\nServer = %s/%s/$arch\n' "$REPO_NAME" "$PKGS_URL" "$ARCH_PREFIX")
    printf '%s\n' "$section" | sed '1d; s/^/    /' | while IFS= read -r line; do say "$(paint 2 "$line")"; done
    [ -n "$DRY_RUN" ] || printf '%s\n' "$section" | $SUDO tee -a /etc/pacman.conf >/dev/null
  fi
  added
  if on_omarchy; then
    # Only the repository's own list is refreshed: omarchy update upgrades
    # the rest, and keeps hyprmoncfg up to date from now on.
    only="$WORK/pacman-$REPO_NAME.conf"
    [ -n "$DRY_RUN" ] || {
      pacman-conf | awk '/^\[/ { keep = ($0 == "[options]") } keep' >"$only"
      printf '[%s]\nSigLevel = Required\nServer = %s/%s/$arch\n' "$REPO_NAME" "$PKGS_URL" "$ARCH_PREFIX" >>"$only"
    }
    quiet $SUDO pacman -Sy --config "$only"
    sync="pacman -S --needed"
  else
    quiet $SUDO pacman -Sy
    sync="pacman -Syu --needed"
  fi
  if [ -n "$aur" ]; then
    # Not --needed: a local build of the same version is still replaced.
    # --ask 4 answers yes to removing the conflicting AUR package.
    quiet $SUDO ${sync% --needed} --noconfirm --ask 4 "$REPO_NAME/$PACKAGE"
    [ -n "$DRY_RUN" ] || ok "Replaced the AUR's $aur with $REPO_NAME's $PACKAGE; your profiles stay as they are"
    return 0
  fi
  quiet $SUDO $sync --noconfirm $PACKAGE
}

# install_panel adds the hyprmoncfg panel to Omarchy's bar, as its own
# README does. Plugins belong to the desktop user, not root, so a root run
# without one leaves the command for next_steps.
PANEL_URL=https://github.com/crmne/omarchy-hyprmoncfg.git
PANEL_TODO=""
install_panel() {
  [ "$PM" = pacman ] && on_omarchy || return 0
  if [ "$(id -u)" = 0 ]; then
    PANEL_TODO=1
    return 0
  fi
  if [ -e "$HOME/.config/omarchy/plugins/crmne.hyprmoncfg" ]; then
    ok "The hyprmoncfg panel is already in Omarchy; it updates with omarchy plugin update"
    return 0
  fi
  show "omarchy plugin add $PANEL_URL --enable --yes"
  [ -n "$DRY_RUN" ] && return 0
  if omarchy plugin add "$PANEL_URL" --enable --yes >"$WORK/panel.log" 2>&1; then
    ok "hyprmoncfg panel added to the Omarchy bar"
  else
    sed 's/^/    /' "$WORK/panel.log" >&2
    say "The panel wasn't added; the command to add it is below."
    PANEL_TODO=1
  fi
}

# use_hyprmoncfg_widgets offers, on Omarchy, the hyprmoncfg Workspaces
# widget in place of Omarchy's Workspaces, and the hyprmoncfg panel in place
# of Omarchy's Display icon: Omarchy's widgets don't follow the workspace plan
# and profiles hyprmoncfg applies. It asks first, since it changes the bar;
# with no terminal to ask on, or a no, it leaves the bar alone and
# next_steps prints the commands. --widgets=hyprmoncfg or --widgets=omarchy answers ahead.
WORKSPACES_URL=https://github.com/crmne/omarchy-hyprmoncfg-workspaces.git
WORKSPACES_ID=crmne.hyprmoncfg-workspaces
WIDGETS=""
WIDGETS_TODO=""
plugin_enabled() {
  omarchy plugin list 2>/dev/null | awk -v id="$1" '$1 == id { found = 1; print $2 } END { if (!found) print "missing" }'
}
widgets_swapped() {
  [ "$(plugin_enabled "$WORKSPACES_ID")" = enabled ] &&
    [ "$(plugin_enabled omarchy.workspaces)" != enabled ] &&
    [ "$(plugin_enabled omarchy.monitor)" != enabled ]
}
ask_widgets() {
  [ -n "$WIDGETS" ] && return 0
  WIDGETS=omarchy
  WIDGETS_TODO=1
  { [ -t 1 ] || [ -t 2 ]; } && { : </dev/tty; } 2>/dev/null || return 0
  say ""
  say "Omarchy's Workspaces and Display widgets don't follow hyprmoncfg's workspace plan"
  say "and profiles. hyprmoncfg Workspaces and the hyprmoncfg panel do."
  printf '%s ' "Use them in place of Omarchy's? (recommended) [Y/n]" >/dev/tty
  answer=""
  read -r answer </dev/tty || return 0
  case "$answer" in
    "" | [Yy]*) WIDGETS=hyprmoncfg; WIDGETS_TODO="" ;;
  esac
}
# take_place ID OMARCHY_ID: put ID where Omarchy's widget is, then turn
# Omarchy's off. Placing first keeps the spot; a bar without Omarchy's
# widget gets ID where its manifest puts it.
take_place() {
  if [ "$(plugin_enabled "$2")" = enabled ]; then
    if [ "$(plugin_enabled "$1")" = enabled ]; then
      omarchy bar move "$1" --before "$2" >>"$WORK/widgets.log" 2>&1 || true
    else
      omarchy plugin enable "$1" --before "$2" >>"$WORK/widgets.log" 2>&1 ||
        omarchy plugin enable "$1" >>"$WORK/widgets.log" 2>&1 || return 1
    fi
    omarchy plugin disable "$2" >>"$WORK/widgets.log" 2>&1 || return 1
  elif [ "$(plugin_enabled "$1")" != enabled ]; then
    omarchy plugin enable "$1" >>"$WORK/widgets.log" 2>&1 || return 1
  fi
}
use_hyprmoncfg_widgets() {
  [ "$PM" = pacman ] && on_omarchy || return 0
  [ "$(id -u)" != 0 ] && [ -z "$PANEL_TODO" ] || return 0
  if [ -z "$DRY_RUN" ] && widgets_swapped; then
    ok "hyprmoncfg Workspaces and the hyprmoncfg panel are on the Omarchy bar"
    return 0
  fi
  ask_widgets
  [ "$WIDGETS" = hyprmoncfg ] || return 0
  [ -e "$HOME/.config/omarchy/plugins/$WORKSPACES_ID" ] || show "omarchy plugin add $WORKSPACES_URL --yes"
  show "omarchy plugin disable omarchy.workspaces; omarchy plugin disable omarchy.monitor"
  [ -n "$DRY_RUN" ] && return 0
  if { [ -e "$HOME/.config/omarchy/plugins/$WORKSPACES_ID" ] ||
    omarchy plugin add "$WORKSPACES_URL" --yes >"$WORK/widgets.log" 2>&1; } &&
    take_place "$WORKSPACES_ID" omarchy.workspaces &&
    take_place crmne.hyprmoncfg omarchy.monitor; then
    ok "hyprmoncfg Workspaces and the hyprmoncfg panel replace Omarchy's Workspaces and Display widgets"
    say "  To go back: omarchy plugin enable omarchy.workspaces; omarchy plugin enable omarchy.monitor"
  else
    sed 's/^/    /' "$WORK/widgets.log" >&2
    say "The widgets weren't switched; the commands are below."
    WIDGETS_TODO=1
  fi
}

need_root() {
  [ -n "$SUDO" ] || [ "$(id -u)" = 0 ] || [ -n "$DRY_RUN" ] ||
    die "installing hyprmoncfg needs root: run the installer as root, or install sudo."
}

next_steps() {
  say ""
  say "Next:"
  say "  $(paint 1 hyprmoncfg)                                  arrange your monitors and save a profile"
  say "  $(paint 1 "systemctl --user enable --now hyprmoncfgd")   switch profiles when monitors change"
  if [ -n "$PANEL_TODO" ]; then
    say "  $(paint 1 "omarchy plugin add $PANEL_URL --enable")"
    say "                                              put the hyprmoncfg panel in the bar"
  fi
  if [ -n "$WIDGETS_TODO" ]; then
    say "  $(paint 1 "omarchy plugin add $WORKSPACES_URL --enable")"
    say "  $(paint 1 "omarchy plugin disable omarchy.workspaces; omarchy plugin disable omarchy.monitor")"
    say "                                              use hyprmoncfg's widgets in place of Omarchy's"
  fi
  say ""
  say "Hyprland has to include the file hyprmoncfg writes: $GUIDE#configure-hyprland"
}

main() {
DRY_RUN=""
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) DRY_RUN=1; shift ;;
    --widgets=hyprmoncfg | --widgets=omarchy) WIDGETS=${1#--widgets=}; shift ;;
    *) echo "hyprmoncfg install: unknown argument $1 (--dry-run, --widgets=hyprmoncfg|omarchy)" >&2; exit 2 ;;
  esac
done
COLOR=""
[ -t 1 ] && [ -z "${NO_COLOR:-}" ] && [ "${TERM:-}" != dumb ] && COLOR=1

[ "$(uname -s)" = Linux ] || die "hyprmoncfg manages Hyprland's monitors, so it runs on Linux, not $(uname -s)."
case "$(uname -m)" in
  x86_64 | amd64 | arm64 | aarch64) ;;
  *) die "hyprmoncfg's packages are for x86_64 and arm64, not $(uname -m). To build it from source: $GUIDE#build-from-source" ;;
esac

SUDO=""
if [ "$(id -u)" != 0 ] && { command -v sudo >/dev/null 2>&1 || [ -n "$DRY_RUN" ]; }; then
  SUDO=sudo
fi
command -v curl >/dev/null 2>&1 || die "the installer needs curl, which isn't installed."
WORK=$(mktemp -d "${TMPDIR:-/tmp}/hyprmoncfg-install.XXXXXX")
trap 'rm -rf "$WORK"' EXIT

os_release
if [ -e /run/ostree-booted ]; then
  die "${PRETTY_NAME:-This system} is image-based: its /usr is read-only, so no package can be installed. Nothing was installed." \
    "Other ways to install it: $GUIDE"
fi
own_package
PM=$(package_manager)
[ -n "$PM" ] || refuse_linux
tool=$PM
[ "$PM" = apt ] && tool=apt-get
command -v "$tool" >/dev/null 2>&1 ||
  die "hyprmoncfg installs with $tool on ${PRETTY_NAME:-$ID}, and $tool isn't here, so nothing was installed." \
    "Other ways to install it: $GUIDE"
need_root
say "Installing hyprmoncfg on ${PRETTY_NAME:-$ID}, with $PM"
case "$PM" in
  apt) install_apt ;;
  dnf) install_dnf ;;
  pacman) install_pacman ;;
  zypper) install_zypper ;;
esac
if [ -n "$DRY_RUN" ]; then
  install_panel
  use_hyprmoncfg_widgets
  say ""
  say "Dry run: nothing changed."
  exit 0
fi
ok "hyprmoncfg $(hyprmoncfg version 2>/dev/null | sed -n '1s/^hyprmoncfg \([^ ]*\).*/\1/p') installed; it updates with the rest of the system"
install_panel
use_hyprmoncfg_widgets
next_steps
}

main "$@"
