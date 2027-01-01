# Building

Everything is driven by one builder, `tools/fpbuild` (Go), started by `build.sh` (Linux,
macOS) or `build.cmd` (Windows). The scripts only download the pinned Go into `.tools/`,
verifying its sha256, and keep all Go state there (`~/go` and `~/.config/go` are not
touched). Results go to `dist/`, logs to `build/logs/`.

## First time

```
./build.sh --pin        # once per clone/tool upgrade: pins versions and sha256
git diff                # review tools.lock, go.mod, go.sum and commit them
./build.sh              # core tests + Android + the current platform
```

On Linux the builder checks the system packages Gio needs (Wayland, X11, EGL/GLES,
xkbcommon, Xcursor, Vulkan headers) and, if something is missing, shows **one** install
command for your distribution (pacman, apt, dnf, zypper) and asks once; `sudo` is called at
most once per run. `--install-system-deps` answers yes automatically.

The Android SDK, NDK and JDK are downloaded into `.tools/` on first use; the SDK licenses
are shown by `sdkmanager` (or accepted with `--accept-android-licenses`).

## Options

| Option | Meaning |
|---|---|
| *(none)* | core tests + Android + the current platform (Linux/Windows x86-64, macOS arm64) |
| `--only linux,windows,macos,android,server` | only these platforms |
| `--arch x86-64,arm,ppc \| all` | architectures (`ppc` is Linux ppc64le only) |
| `--all` | all platforms and architectures; whatever this machine cannot build is skipped |
| `--package deb,rpm,arch,flatpak,zip,winget,scoop,dmg,aab` | packages; a format adds its platform |
| `--package-all` | all formats for the built platforms |
| `--play` | same as `--package aab` (Google Play) |
| `--fdroid` | unsigned APK for F-Droid; SDK/NDK from `ANDROID_HOME`/`ANDROID_NDK_HOME` |
| `--no-tests` | skip the core tests |
| `--pin` | pin versions and sha256 in `tools.lock`, `go.mod`, `go.sum` |
| `--accept-android-licenses` | accept the Android SDK licenses without asking |
| `--install-system-deps` | install Linux system packages without asking |
| `--dry-run` | only show the plan |
| `--install-server` / `--remove-server` | sync server as a systemd service, see [sync-server.md](sync-server.md) |

## Where things are built

- **Linux** on the same architecture builds natively (cgo). Other architectures (arm64,
  ppc64le) and Linux builds from macOS/Windows run in a podman/docker container (Debian 12
  multiarch with a cross compiler, glibc ≥ 2.36).
- **Windows** is pure Go (no cgo) and builds anywhere; the icon and DPI manifest are embedded.
- **macOS** builds only on a Mac with the Xcode Command Line Tools (both Intel and ARM);
  the app is ad-hoc signed unless `FP_MACOS_SIGN_IDENTITY` is set.
- **Android** builds on Linux x86-64, macOS and Windows: `gogio` → `.aar`, then `aapt2`, `d8`,
  16 KB page alignment and signing. Three flavors: the regular APK (all-files access for a
  Syncthing folder, signed with `release.p12`), the F-Droid APK (unsigned) and the Google
  Play AAB (no all-files access, signed with the upload key `upload.p12`).
- **Server** (`fpsync-server`) is pure Go for Linux x86-64/arm64.

## Packages

- **deb, rpm, Arch** are written by the builder itself — no dpkg/rpmbuild/makepkg needed;
  dependencies are derived from the ELF file.
- **flatpak** is built with flatpak-builder from the finished Linux build (for local
  installs; Flathub builds from source, see [publishing/flathub.md](publishing/flathub.md)).
- **winget/scoop** manifests include sha256; set `FP_RELEASE_URL` to the release download
  location (default: this repository's GitHub releases).
- **Linux tarball** contains `install-desktop.sh`, which adds a launcher to the user's menu
  without sudo (`--remove` removes it).

## Environment variables

| Variable | Meaning |
|---|---|
| `FP_SIGNING_DIR` | signing keys (`release.p12`, `upload.p12` and their `.pass` files). Linux default: `~/.local/share/family-planner-signing`. **Back it up** — without the key an update cannot be installed over the old version or uploaded to Play. |
| `FP_RELEASE_URL` | download URL prefix for winget/scoop manifests |
| `FP_MACOS_SIGN_IDENTITY` | codesign identity for macOS |
| `FP_ANDROID_ABIS` | restrict Android ABIs (default: all) |
| `FP_CONTAINER` | `podman` or `docker` |
| `SOURCE_DATE_EPOCH` | timestamp for reproducible archives |

## Tests

`./build.sh` runs `go test ./internal/...` first (model, grid, gestures, storage, printing,
sync, translations). Among them:

- `TestCatalog` — every UI string has a Russian translation with matching `%` verbs, and no
  Cyrillic appears in code strings outside the catalog;
- `TestEnglishComments` — no Cyrillic in any Go comment (the repository is English-only);
- `TestFallback` — unsupported system languages fall back to English.

PDF samples for manual checks: `FP_PDF_OUT=/tmp/pdf go test ./internal/pdf` (with the Go
from `.tools/` on `PATH`).

## Icons

The icon source is `assets/icon/make_icons.py` (draws an SVG; needs cairosvg and Pillow).
The generated PNGs are committed, so builds need neither Python nor cairosvg.
