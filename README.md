# Family Planner

[Русская версия](README.ru.md)

A day planner for the whole family. Family members are columns, time runs down the
screen: drag a frame across several columns to create one shared event, move and
resize it, and print the day as a black-and-white A4 sheet for the fridge.

Native UI built with Go + [Gio](https://gioui.org) (GPU-rendered, no browser engine).
Works offline on Linux, Windows, macOS and Android. Data is plain JSON files in a
folder you choose — sync it with Syncthing, or use the optional end-to-end encrypted
real-time sync through your own server.

## Features at a glance

- **Day grid** — members in columns (or rows after “↔ Rotate”), 15-minute slots,
  7:00–21:00 by default; the grid grows to fit events outside the range.
- **One event, many people** — a frame across adjacent columns creates a single
  event; non-adjacent members are drawn as linked parts of the same event.
- **Direct manipulation** — drag the body to move, the top/bottom edge to change time,
  the left/right edge to add or remove members. Overlaps for one person are
  highlighted in amber.
- **Phones** — swipe scrolls, long press starts a frame, tap selects, a second tap
  renames. The title field stays above the on-screen keyboard.
- **Undo/redo** for every change (Ctrl+Z / Ctrl+Shift+Z / Ctrl+Y).
- **Printing** — one A4 sheet, portrait or landscape, checkbox per event, footnotes
  for labels that do not fit, “Blank template”, deterministic PDF.
- **Sync** — Syncthing-friendly files (atomic writes, change polling) plus optional
  real-time CRDT sync through `fpsync-server` (AES-256-GCM on the device, TLS 1.3,
  the server only stores ciphertext).
- **Languages** — English and Russian. “As in the system” follows the OS; any other
  system language (Spanish, Vietnamese, …) falls back to English.

Full description with all gestures, settings and file formats: **[docs/user-guide.md](docs/user-guide.md)**.

## Build

```
./build.sh  (Linux, macOS)   |   build.cmd  (Windows)
  --pin                 once: versions and sha256 → commit tools.lock, go.mod, go.sum
  (no options)          tests + Android + the current platform (Linux/Windows x86-64, macOS arm64)
  --only linux,windows,macos,android,server
  --arch x86-64,arm,ppc | all
  --all                 all platforms and architectures; impossible here → "SKIPPED"
  --package deb,rpm,arch,flatpak,zip,winget,scoop,dmg,aab    --package-all
  --play                .aab for Google Play        --fdroid   unsigned APK for F-Droid
  --dry-run             show the plan
  --install-server      build, install and start the sync server as a systemd service
  --remove-server       stop and remove it (--purge also deletes its data)
```

- The scripts only install the pinned Go into `.tools/` and run the shared builder
  `tools/fpbuild` (Go). `build.sh` also works with macOS bash 3.2; `build.cmd` uses
  curl/tar/certutil, no PowerShell.
- **Linux on another architecture** (arm64, ppc64le) and Linux from macOS/Windows are
  built in a podman/docker container (Debian 12 multiarch, glibc ≥ 2.36). **macOS** is
  built only on a Mac with the Xcode CLT; both Intel and ARM from any Mac.
- **deb, rpm, Arch** packages are written by the builder itself (no dpkg/rpmbuild/makepkg
  needed); dependencies are read from the program's ELF. **flatpak** uses flatpak-builder.
  **winget/scoop** manifests include sha256; the download location is `FP_RELEASE_URL`.
- **Signing keys:** APK — `release.p12`, Play — `upload.p12` in `FP_SIGNING_DIR`
  (Linux default `~/.local/share/family-planner-signing`). **Back them up.**

Details: [docs/building.md](docs/building.md).

## Real-time sync server

```
./build.sh --install-server                       # LAN: uses this machine's IP
./build.sh --install-server --server-url https://planner.example.org:8443
./build.sh --remove-server                        # keeps data; --purge deletes it
```

The script builds `fpsync-server`, installs it as the `fpsync-server` systemd service,
starts it and prints the **server code** plus connection steps. On the first device:
*Settings → Real-time sync → paste the server code → Create family*; on the others, paste
the **family code** → *Connect*. Everything else — running by hand, reverse proxies,
firewalls, backups: **[docs/sync-server.md](docs/sync-server.md)**.

## Publishing

Step-by-step guides for store releases and updates:

- [F-Droid](docs/publishing/fdroid.md)
- [Google Play](docs/publishing/google-play.md)
- [Flathub](docs/publishing/flathub.md)
- [Release checklist](docs/publishing/README.md)

## Syncthing

Atomic-write temp files are named `~fp-*.tmp`. Add to `.stignore`: `(?d)~fp-*.tmp`.

## Privacy

No analytics, no ads, no data collection: [PRIVACY.md](PRIVACY.md).

## License

GNU General Public License v3.0 (`GPL-3.0-only`), full text in `LICENSE`.
The embedded DejaVu Sans font has its own free license: `internal/fonts/LICENSE-DejaVu.txt`.
