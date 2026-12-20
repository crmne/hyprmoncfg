# Packaging hyprmoncfg

This repository owns the application, shared installation assets, distribution
recipes, and release automation. Edit packaging here and export the generated
recipes to the distribution's publishing repository.

The [native-packages](https://rubygems.org/gems/native-packages) gem builds binary
packages, renders the AUR recipes, and handles downstream repositories from
`native-packages.yaml`. GoReleaser builds the Linux archives and offline Go
dependency archive. Hyprmoncfg keeps the generator for the other distributions'
source recipes in `scripts/package_sources.rb`; it uses the same gem's release
helpers. No packaging Gemfile or wrapper is needed.

## Layout

| Path | Purpose |
|---|---|
| `.goreleaser.yml` | Linux binary and offline dependency archives |
| `packaging/applications`, `icons`, `systemd` | Shared installation assets |
| `packaging/arch` | AUR `PKGBUILD` templates for the stable, binary, and Git packages |
| `packaging/debian` | Debian/Ubuntu source packaging, including changelog history |
| `packaging/rpm` | Source RPM spec for openSUSE OBS |
| `packaging/alpine`, `void`, `slackware` | Native source recipes |
| `packaging/gentoo` | Source and binary ebuilds and maintainer metadata |
| `packaging/nix` | Nix source package |
| `native-packages.yaml` | Tool versions, DEB/RPM targets and contents, AUR templates, downstream repositories |
| `scripts/package_sources.rb` | Source recipes for Debian, RPM, Alpine, Void, Slackware, Gentoo, and Nix |

Files ending in `.in` are templates. Release versions, commits, Go requirements,
and checksums come from the requested tag and its published assets. There is no
second version number to maintain. `native-packages build` renders each AUR
template into a standalone `PKGBUILD` and generates `.SRCINFO` with `makepkg`
(or an Arch container when `makepkg` is not installed). The three templates must
install the same files; `scripts/packages_test.rb` checks this.

Binary packages and AUR recipes go under `dist/packages/<version>/`; use
`native-packages publish --from dist/packages/<version> --to github` to attach a
verified build to its release. Local archive inputs under `dist/` can be packaged
with `native-packages build --version VERSION`. Generated source recipes go under
ignored `dist/packaging/<version>/`; source-recipe downloads are
cached under `.cache/packaging/<version>/`. Managed downstream checkouts live in
`.cache/packaging/repos/`, with pending update records in `.cache/packaging/state/`.
These directories are ignored by Git.

## Recovering an AUR upgrade blocked by an old Go cache

An existing `hyprmoncfg` source build can leave read-only directories under
`src/go-mod`. On the next upgrade, `makepkg` may fail at
`Removing existing $srcdir/ directory...` with `Permission denied` for files in
that cache. It can then report `An unknown error has occurred` and yay can report
`signal: user defined signal 1`. The failure happens during cleanup, before the
new sources are extracted or compiled.

Commit `4006abe` makes the offline dependency archive owner-writable and is
included in v1.22.0. That prevents newly extracted archives from carrying the old
permissions, but cannot repair a cache left by an earlier build: makepkg tries
to remove that cache before extracting the fixed archive. A `prepare()` change
in the new recipe would also run too late for this cleanup failure.

After the failed build has exited, remove only its Go module cache using Go's
cache-aware cleanup. For yay's default build directory:

```sh
GOMODCACHE="$HOME/.cache/yay/hyprmoncfg/src/go-mod" go clean -modcache
```

Run this as the user who owns the build directory, without `sudo`. If the error
shows a different build location, use that location's `src/go-mod` as the
absolute `GOMODCACHE` path. The command removes downloaded build dependencies;
it does not remove the installed application or saved monitor profiles. Retry
the original update command afterward, for example `yay -S hyprmoncfg` or
`omarchy update`.

See [Go's module-cache cleanup documentation](https://go.dev/ref/mod#go-clean-modcache)
for why ordinary recursive deletion can fail on these directories.

## Updating every package

After the GitHub release has finished publishing:

```sh
git fetch origin --tags
gem install native-packages --version 0.17.0
native-packages validate
native-packages build --release v1.18.3
ruby scripts/package_sources.rb prepare 1.18.3
```

Requirements: Ruby 3.2+, native-packages 0.17.0, nFPM 2.47.0, Git, curl, `bsdtar`, `readelf`, Go at least
as new as the release's `go.mod`, Nix (`nix hash path`, without a Nix daemon), and Arch's `makepkg`
or Docker for AUR metadata. The Packaging GitHub
Actions workflow provides the required tools if you prefer to run this in CI.
Install the test dependency and run the application's source-recipe tests with:

```sh
gem install minitest --version 6.0.6
ruby scripts/packages_test.rb
```

The shared repository runs the repository-client tests, using temporary local
Git repositories and fake API clients without publishing to real destinations.

The source-recipe command downloads the source, both binary archives, and offline Go modules;
verifies the release assets against `checksums.txt`; computes distro checksums
and Gentoo manifests; calculates Nix's vendor hash from an offline `go mod vendor`;
and generates every recipe. GitHub's automatic source archive is downloaded over
HTTPS and hashed separately because it is not listed in the release checksums.
The release commit and dates come from the local tag. Fetch tags before use.

All files are prepared and checked in a temporary directory before the result
appears. Existing output directories are refused, so use `--output` to compare
another rendering after editing templates:

```sh
ruby scripts/package_sources.rb prepare 1.18.3 --output dist/packaging-review
ruby scripts/package_sources.rb check dist/packaging-review
```

The output includes `release.json` with all versions, URLs, and hashes. Recipes
reference the published release assets and can be used without the sibling
packaging workspaces. Nix's `default.nix` can be evaluated with
`pkgs.callPackage ./default.nix { }` using a Nixpkgs version with a sufficiently
new Go compiler.

## Tracking downstream repositories

[`native-packages.yaml`](native-packages.yaml) is the registry of
publishing destinations. It records the public upstream URL, authenticated push
URL, fork where applicable, target branch, package paths, version extraction, and
publishing method. Credentials stay in your SSH agent or environment.

Each destination keeps its own Git history in an ignored checkout. Inside that
checkout, `upstream` points to the distribution repository and `origin` points to
your fork or the directly writable package repository. The application repository
does not need extra remotes or submodules. Existing sibling checkouts are untouched.

```sh
native-packages repositories
native-packages status
native-packages status aur
native-packages status --json
native-packages status --offline
```

Live status fetches upstream recipe versions and lists open package PRs/MRs,
alongside locally prepared or pushed updates. It reports failed reads as unknown
and exits unsuccessfully if a remote or API cannot be checked. Offline status uses
cached Git refs and omits live request queries. A recipe in Git does not establish
that a distribution has built or published a binary package. Service destinations
such as OBS are listed with their URLs and remaining steps; their build
status is not queried.

GitHub request discovery needs the `gh` CLI authenticated for read access. Alpine
request discovery uses GitLab's public API. Initial Git checkouts are shallow and
sparse to keep large repositories manageable; fetch more history or disable sparse
checkout in the managed directory when native tooling needs the full tree.

## Staging and publishing

Generate recipes once, then choose one target, the `aur` group, or `all`:

```sh
ruby scripts/package_sources.rb prepare 1.18.3
native-packages stage all dist/packaging/1.18.3
native-packages diff nixpkgs
```

AUR recipes come from the native-packages build rather than the source-recipe
generator:

```sh
native-packages build --release v1.18.3 --output dist/packages/1.18.3
native-packages stage aur dist/packages/1.18.3/recipes
native-packages diff aur
```

`stage` fetches the destination, creates a local working branch, and stages the
mapped files. It makes no commits or remote writes. Manual destinations print
their remaining steps. An existing open request from the configured fork is reused
so its branch and review history survive a release update. If several requests
match, set `proposal_branch` in the registry to the one you intend to update.

Review the diff and run the destination's native checks. Changes from downstream
maintainers may need to be carried into the central templates or reconciled in
the staged recipe. You can edit files inside `.cache/packaging/repos/<target>/`
and use `git add` there before publishing. New Gentoo ebuilds and DIST entries are
added while older ebuilds, Manifest entries, and unrelated files are retained.

AUR publication uses your Git identity and AUR SSH credentials:

```sh
native-packages publish aur
```

This commits and pushes changed recipes to the three independent AUR repositories.
Use `aur-source`, `aur-bin`, or `aur-git` to target just one package. To stage and
push a verified build in one step, as release CI does, run
`native-packages publish --from dist/packages/1.18.3 --to aur`.

For Nixpkgs, Alpine, or Blackhole, staging writes a submission draft under
`.cache/packaging/submissions/`. Review it, update the native validation results,
and pass it explicitly:

```sh
native-packages publish nixpkgs --body-file .cache/packaging/submissions/nixpkgs.md
native-packages publish alpine --body-file .cache/packaging/submissions/alpine.md
native-packages publish blackhole --body-file .cache/packaging/submissions/blackhole.md
```

GitHub publishing needs `gh` authentication and SSH access to the configured fork.
Alpine publishing needs SSH access to `crmne/aports` and an `ALPINE_GITLAB_TOKEN`
environment variable with API access to that fork. These commands push the branch,
then create or update its request; repeat runs reuse the existing request. Submit
each PR/MR target individually with its own description. The draft includes the
previous request body or repository template, which must be checked for stale
claims. Follow the destination's contribution instructions linked in the registry,
including [Nixpkgs' contribution rules](https://github.com/NixOS/nixpkgs/blob/master/CONTRIBUTING.md).

GURU publishes directly to `dev`, with signed commits, signoff, and signed pushes:

```sh
native-packages diff guru
# Run native package validation before publishing.
native-packages publish guru
```

Configure your GURU identity, SSH access, and OpenPGP signing key first. Follow the
[GURU contributor instructions](https://wiki.gentoo.org/wiki/Project:GURU/Information_for_Contributors)
and run `pkgcheck` in an appropriate Gentoo environment. Status reads GURU's
`master` branch, so an update pushed to `dev` can still be pending there.

Publication refuses unstaged changes, untracked files, changes outside the staged
package paths, and unexpected remote advances. It never force-pushes. If someone
updates the destination after staging, commit your reviewed changes in the managed
checkout, fetch `origin`, and rebase onto the destination branch reported by the
error before retrying. Sign your manual commits when the destination requires it.
Conflicts need review. Already pushed targets are safe to retry if a later push or
request fails; publication across several repositories is not atomic.

Staging the same pending release again preserves local work. A different pending
release or edits after publication must be resolved before staging another update.
Keep managed checkouts and their staging records together; they contain any
unpublished work.

### Destinations with native upload workflows

The registry also tracks destinations whose upload process needs additional tools:

| Destination | Generated payload | Remaining publishing step |
|---|---|---|
| openSUSE OBS | `rpm/hyprmoncfg.spec` plus cached source/deps archives | Upload the spec and sources with `osc` |
| Debian Salsa / mentors | `debian/` plus source/deps archives | Import the upstream tag with `git-buildpackage`, build/sign the native source package, and follow the sponsorship/upload process |
| Void Linux official | `void/template` | Resolve the Hyprland dependency requirement; Blackhole is the active submission target |
| SlackBuilds.org | `slackware/` | Validate on supported Slackware and submit the payload |

For automated Git destinations, native validation still includes `abuild` for
Alpine, `xbps-src` for Blackhole, `pkgcheck` and a package build for GURU, and the
Nixpkgs package build and contribution checks. The generator's syntax and checksum
checks do not replace these builds.

The previous `hyprmoncfg-packaging`, `distro-submissions`, AUR, and distribution
checkouts were the migration inputs. They can remain as historical workspaces;
future recipe edits and destination configuration belong here.

## CI

Push a stable `vX.Y.Z` tag through the normal release process. GoReleaser publishes
Linux archives, offline dependencies and `checksums.txt`. The Packaging workflow
then invokes the pinned native-packages workflow, which builds amd64/arm64 DEB/RPM
files and the AUR recipes, attaches them to the release, and pushes the AUR
recipes. In parallel it prepares the other source recipes with the generator,
and a following release job attaches that archive.

### Prereleases

A tag with a `-` (`v1.2.3-beta.1`, `-alpha.N`, `-rc.N`) runs the same workflows
as a prerelease. Commit its notes as `docs/releases/1.2.3-beta.1.md` first.
GoReleaser publishes the archives and the release is marked a prerelease. Its
DEB, RPM and Arch packages are then built from the same
[`native-packages.yaml`](native-packages.yaml) (`release.prereleases: true`),
attached to the prerelease and, while `PUBLISH_HOSTED` is true, published to the
**beta channel** of the repositories at pkgs.plenty.is. The beta channel is a
repository of its own in each stable one's `beta/` folder (`apt/beta`,
`rpm/beta`, `arch/beta`), named `plenty-beta` and signed by the same key. A
prerelease goes there alone; a stable release goes to stable and then to beta,
so beta always offers the newest build of either kind. `beta: true` on `apt`,
`dnf` and `pacman` turns it on.

Nobody gets a prerelease without adding the beta repository: the stable
repositories and the AUR never see one. native-packages leaves every recipe in
`templates` to stable releases and says so in the build's log, the workflow
skips the AUR push, and the Packaging workflow generates and attaches no source
recipes for the other distributions.

The repositories are shared with Plenty's other apps. Every app that publishes
there must use native-packages 0.16.1 or later, or its stable release indexes
the beta RPMs into the stable repository.

Delete a test prerelease with `gh release delete v1.2.3-beta.1 --cleanup-tag`.
That leaves its packages in the beta repositories.

`packaging-checksums.txt` covers the binary packages and
`hyprmoncfg-<version>-packaging.tar.xz` (the AUR recipes);
`source-packaging-checksums.txt` covers `hyprmoncfg-<version>-source-recipes.tar.xz`.
The original `checksums.txt` is preserved. No follow-up version commit or AI
session is needed for packaging updates.

Packaging changes also run the application generator tests, validate native shell
recipes, and build/inspect snapshot Debian and RPM packages and AUR recipes in CI.
The Packaging workflow can be dispatched with a published version to regenerate
recipes, and with `publish` also checked to attach packages and push the AUR
recipes for that release. A dispatch replaces the release's native-packages assets
but not the source-recipe archive.
These checks do not replace each distribution's native package build and review.

To publish AUR packages automatically after releases, configure repository secrets
`AUR_SSH_KEY` and `AUR_KNOWN_HOSTS`
(the verified AUR host-key entry), then set repository variable `PUBLISH_AUR=true`.
Generation and binary package publication work without those credentials.
Release tags must point to a commit on `main`; the release workflow stops otherwise.

## Upstream Release Assets

Each tagged release publishes:

- `hyprmoncfg_<version>_linux_amd64.tar.gz`
- `hyprmoncfg_<version>_linux_arm64.tar.gz`
- `hyprmoncfg-<version>-deps.tar.xz`
- Native `.deb` and `.rpm` packages for amd64/x86_64 and arm64/aarch64
- `checksums.txt`
- `hyprmoncfg-<version>-packaging.tar.xz` (AUR recipes), `hyprmoncfg-<version>-source-recipes.tar.xz` (other distributions), `packaging-checksums.txt` and `source-packaging-checksums.txt` after stable release packaging succeeds (a prerelease has its packages and neither recipe archive)
- GitHub's automatic source archive for the tag

The binary archives contain:

- `hyprmoncfg`
- `hyprmoncfgd`
- `README.md`
- `LICENSE`
- `packaging/applications/hyprmoncfg.desktop`
- `packaging/applications/hyprmoncfg-omarchy.desktop`
- `packaging/icons/hyprmoncfg.svg`
- `packaging/systemd/hyprmoncfgd.service`
- `packaging/systemd/hyprmoncfgd.local.service`

Source-based packages should avoid fetching Go modules during the package build.
Use a pre-fetched Go module cache tarball or the distro's native Go dependency
mechanism.

## Dependencies

Runtime:

- `hyprland`, specifically `hyprctl` in `PATH`
- `systemd` only for the packaged user service
- UPower is optional; it improves immediate lid-change detection

Build time:

- Go `1.26.1` or newer, matching `go.mod`

## Build From Source

Packagers should set build metadata through `internal/buildinfo`:

```sh
version=1.18.2
commit="$(git rev-parse --short HEAD)"
build_date="$(date -u +%FT%TZ)"
ldflags="-s -w"
ldflags="$ldflags -X github.com/crmne/hyprmoncfg/internal/buildinfo.Version=$version"
ldflags="$ldflags -X github.com/crmne/hyprmoncfg/internal/buildinfo.Commit=$commit"
ldflags="$ldflags -X github.com/crmne/hyprmoncfg/internal/buildinfo.Date=$build_date"

CGO_ENABLED=0 go build -trimpath -mod=readonly -ldflags "$ldflags" -o hyprmoncfg ./cmd/hyprmoncfg
CGO_ENABLED=0 go build -trimpath -mod=readonly -ldflags "$ldflags" -o hyprmoncfgd ./cmd/hyprmoncfgd
go test ./...
```

For offline builds with a Go module cache tarball:

```sh
tar -xf hyprmoncfg-1.18.2-deps.tar.xz
GOMODCACHE="$PWD/go-mod" GOPROXY=off CGO_ENABLED=0 go build -trimpath -mod=readonly ./cmd/hyprmoncfg
```

## Installed Files

Recommended installed files:

```text
/usr/bin/hyprmoncfg
/usr/bin/hyprmoncfgd
/usr/share/applications/hyprmoncfg.desktop
/usr/share/applications/hyprmoncfg-omarchy.desktop
/usr/share/icons/hicolor/scalable/apps/hyprmoncfg.svg
/usr/share/licenses/hyprmoncfg/LICENSE
/usr/share/doc/hyprmoncfg/README.md
```

For systemd-based distros, also install:

```text
/usr/lib/systemd/user/hyprmoncfgd.service
```

Do not enable or start the user service from package scripts. Users should opt in
with:

```sh
systemctl --user enable --now hyprmoncfgd
```

For non-systemd distros, document `exec-once = hyprmoncfgd` in Hyprland config as
the daemon startup path.

## Smoke Tests

After packaging, run:

```sh
hyprmoncfg version
hyprmoncfg --help
hyprmoncfgd --help
test -f /usr/share/applications/hyprmoncfg.desktop
test -f /usr/share/applications/hyprmoncfg-omarchy.desktop
test -f /usr/share/icons/hicolor/scalable/apps/hyprmoncfg.svg
```

In a real Hyprland session, also verify:

```sh
hyprmoncfg list
systemctl --user daemon-reload
systemctl --user status hyprmoncfgd
```
