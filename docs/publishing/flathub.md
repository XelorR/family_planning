# Publishing on Flathub

Flathub builds the app **from source** in the Flatpak sandbox, from a manifest kept in a
repository under https://github.com/flathub. You submit once via a pull request to
`flathub/flathub`; afterwards the app gets its own repository
`flathub/<app-id>` where updates are made.

Flathub documentation: [Requirements](https://docs.flathub.org/docs/for-app-authors/requirements),
[Submission](https://docs.flathub.org/docs/for-app-authors/submission),
[MetaInfo guidelines](https://docs.flathub.org/docs/for-app-authors/metainfo-guidelines/),
[Verification](https://docs.flathub.org/docs/for-app-authors/verification).

## Before you start

**Generative-AI policy.** Flathub has a strict policy on AI-generated content. As reported in
late 2026, it requires you to **disclose** AI-generated application code, documentation and
packaging (which parts and roughly how much), it does **not accept AI-written or AI-assisted
Flatpak manifests**, and AI tools must not author or automate the submission pull request,
its description or replies. Read the current *Generative AI policy* section of the
[requirements](https://docs.flathub.org/docs/for-app-authors/requirements) yourself before
submitting. In practice for this project:

- write the Flathub manifest **by hand** — this repository intentionally contains no Flathub
  manifest; the checklist below only describes what it must do;
- disclose in the PR which parts of the app were written with an AI assistant;
- write and open the PR yourself, and disable automatic Copilot reviews on your fork;
- be prepared that reviewers may still reject the submission at their discretion.

**App ID.** The current ID `app.familyplanner` implies the domain `familyplanner.app`;
Flathub verifies ownership of the domain behind the ID. Options:

- **`io.github.xelorr.FamilyPlanner`** (recommended): verified by logging in to Flathub with
  the GitHub account that owns `xelorr/family_planning`. Only the Flatpak uses this ID; the
  Android package name stays `app.familyplanner`. In the manifest, rename the desktop file,
  icon and MetaInfo to the new ID (flatpak-builder module options `rename-desktop-file`,
  `rename-icon`, `rename-appdata-file`) and build with
  `-ldflags "-X gioui.org/app.ID=io.github.xelorr.FamilyPlanner"` so that the Wayland
  `app_id` matches the desktop file (otherwise the window has no icon).
- keep `app.familyplanner` only if you own `familyplanner.app` and can put a token at
  `https://familyplanner.app/.well-known/org.flathub.VerifiedApps.txt` or in DNS.

## One-time submission

1. **Complete the MetaInfo file** `packaging/linux/app.familyplanner.metainfo.xml` (Flathub
   lints it strictly). Add:
   - `<developer id="io.github.xelorr"><name>…</name></developer>`;
   - (`<url type="homepage">` and `<url type="bugtracker">` are already there);
   - `<screenshots>` with at least one `<screenshot type="default">` whose `<image>` is an
     **absolute URL** to a PNG in this repository, e.g.
     `https://raw.githubusercontent.com/xelorr/family_planning/v0.2.0/docs/screenshots/main-desktop.png`
     (capture it first, see [screenshots](../screenshots/README.md));
   - `<releases>` with a `<release version="0.2.0" date="YYYY-MM-DD">` entry (the source file
     contains `@VERSION@`, which the Linux packages replace; in the Flathub build replace it
     too, or keep a separate MetaInfo file in the Flathub repository);
   - `<branding>` colors (the icon purple is `#5F4BA0`), `<content_rating type="oars-1.1"/>`
     is already present.
2. **Tag the release** in this repository (`v0.2.0`) and push the tag.
3. **Generate offline Go sources.** Flathub builds without network access, so every Go
   module must be a declared source. The usual tool is
   [flatpak-go-mod](https://github.com/dennwc/flatpak-go-mod):
   ```
   git checkout v0.2.0
   PATH="$PWD/.tools/go-1.27.5-linux-amd64/bin:$PATH" \
     go run github.com/dennwc/flatpak-go-mod@latest .
   ```
   It writes `go.mod.yml` (archive sources from proxy.golang.org with sha256) and
   `modules.txt` (placed into `vendor/`). Both go into the Flathub repository next to the
   manifest. Re-run it whenever `go.mod` changes.
4. **Write the manifest** `<app-id>.yml` yourself. It needs:
   - runtime `org.freedesktop.Platform` / SDK `org.freedesktop.Sdk`, current stable branch
     (26.08 at the time of writing; check `flatpak remote-info flathub org.freedesktop.Platform//26.08`);
   - SDK extension `org.freedesktop.Sdk.Extension.golang` with its `bin` on `PATH`. Check
     that its Go version is at least the `go` line in `go.mod` (1.27); set `GOTOOLCHAIN=local`;
   - finish-args: `--share=ipc`, `--socket=wayland`, `--socket=fallback-x11`, `--device=dri`;
     `--share=network` (only used for the optional real-time sync); file access for the data
     folder — prefer a narrow permission such as `--filesystem=xdg-documents` or the
     Syncthing folder over `--filesystem=home`, and explain the choice in the PR. PDFs are
     saved to Downloads, so add `--filesystem=xdg-download`;
   - one module building from a `git` source with `tag: v0.2.0` and its `commit` hash, plus
     `go.mod.yml`; build with `go build -mod=vendor -trimpath` using
     `-ldflags "-X main.version=0.2.0 -X gioui.org/app.ID=<app-id>"` from `./cmd/familyplanner`;
   - install the binary to `/app/bin/family-planner`, the desktop file to
     `/app/share/applications/`, the MetaInfo to `/app/share/metainfo/`, the PNG icons from
     `assets/icon/hicolor/` to `/app/share/icons/hicolor/` (same layout as `packaging/arch/PKGBUILD`),
     and `LICENSE` to `/app/share/licenses/<app-id>/`.
   - Optional `flathub.json` if you want to limit architectures (both x86_64 and aarch64 should
     work).
5. **Build, run and lint locally:**
   ```
   flatpak install -y flathub org.flatpak.Builder
   flatpak remote-add --if-not-exists --user flathub https://dl.flathub.org/repo/flathub.flatpakrepo
   flatpak run --command=flathub-build org.flatpak.Builder --install <app-id>.yml
   flatpak run <app-id>
   flatpak run --command=flatpak-builder-lint org.flatpak.Builder manifest <app-id>.yml
   flatpak run --command=flatpak-builder-lint org.flatpak.Builder repo repo
   ```
   Check: the window icon, printing (PDF in Downloads, opening the viewer through the portal),
   choosing a data folder, the Russian translation (`LANGUAGE=ru flatpak run <app-id>`) and
   sync with your server. Record a short demo video — the PR template asks for one.
6. **Open the submission PR:**
   ```
   gh repo fork --clone flathub/flathub && cd flathub && git checkout --track origin/new-pr
   git checkout -b family-planner new-pr
   # add <app-id>.yml, go.mod.yml, modules.txt (and flathub.json if used)
   git add . && git commit -m "Add <app-id>" && git push -u origin family-planner
   ```
   On github.com open a pull request **against the `new-pr` branch** (not `master`), titled
   `Add <app-id>`, fill in the template (description, demo video, AI disclosure, your role as
   the author) and explain the permissions.
7. **Review.** A test build runs on the PR (`bot, build` comments). After approval you get
   write access to the new repository `flathub/<app-id>`.
8. **Verify the app:** log in at https://flathub.org with GitHub → *Developer portal* → your
   app → *Verification*.

## Updating

Updates never go through `flathub/flathub` again:

1. Release in this repository ([checklist](README.md#release-checklist-every-release)), tag
   `vX.Y.Z`.
2. In `flathub/<app-id>`: create a branch, change `tag:` and `commit:` of the git source,
   re-run `flatpak-go-mod` if `go.mod` changed (replace `go.mod.yml`/`modules.txt`), add a
   `<release version="X.Y.Z" date="…">` entry to the MetaInfo.
3. Open a pull request in that repository; the bot builds it. Test the build (the bot posts
   install instructions), then merge. The update reaches users within a few hours.
4. When the freedesktop runtime branch approaches end of life, bump `runtime-version` (and
   the golang extension branch) in the same way.
