# Publishing and releases

Guides (written as step-by-step checklists):

- [F-Droid](fdroid.md) — free software Android store; builds from source itself.
- [Google Play](google-play.md) — the `play` flavor (`.aab`), no all-files access.
- [Flathub](flathub.md) — Linux desktop; builds from source in the Flatpak sandbox.

## Version numbers

- The version lives in `VERSION` (`MAJOR.MINOR.PATCH`, e.g. `0.2.0`).
- Android `versionCode` is derived from it: `MAJOR*10000 + MINOR*100 + PATCH`
  (`0.2.0` → `200`, `1.4.12` → `10412`). Keep MINOR and PATCH below 100 so the code always
  grows. Both stores reject an upload whose versionCode is not higher than the last one.
- Git tags are `vMAJOR.MINOR.PATCH` (`v0.2.0`). F-Droid and Flathub build from the tag.

## Release checklist (every release)

1. Update `VERSION`.
2. Write the changelog (up to 500 characters each) in
   `fastlane/metadata/android/en-US/changelogs/<versionCode>.txt` and
   `fastlane/metadata/android/ru-RU/changelogs/<versionCode>.txt`.
3. If the Flathub/Linux description changed, update
   `packaging/linux/app.familyplanner.metainfo.xml`; add a `<release>` entry to the Flathub
   metainfo (see [flathub.md](flathub.md#updating)).
4. Update the version in `packaging/fdroid/app.familyplanner.yml` and
   `packaging/arch/PKGBUILD` (`pkgver`).
5. Run all tests and builds: `./build.sh --all --package-all` (plus `./build.sh --play` and
   `./build.sh --fdroid` with `ANDROID_HOME`/`ANDROID_NDK_HOME` set, to check both flavors).
6. Commit, tag and push:
   ```
   git commit -am "Release 0.3.0"
   git tag -a v0.3.0 -m "Family Planner 0.3.0"
   git push && git push --tags
   ```
7. Create a GitHub release for the tag and attach the files from `dist/` (Linux tarballs
   and packages, Windows zips, the APK, `fpsync-server-*`). winget/scoop manifests expect
   them under `https://github.com/xelorr/family_planning/releases/download/v<version>/`
   (override with `FP_RELEASE_URL`).
8. Stores: [Google Play](google-play.md#updating) (upload the `.aab`),
   [F-Droid](fdroid.md#updating) (merge request to fdroiddata),
   [Flathub](flathub.md#updating) (pull request to the app's Flathub repository).

## Signing keys — back them up

| Key | File (in `FP_SIGNING_DIR`) | Used for | If lost |
|---|---|---|---|
| release | `release.p12` + `release.pass` | APK from GitHub releases | users must uninstall to install an update |
| upload | `upload.p12` + `upload.pass` | Google Play uploads | request an upload key reset in Play Console |

F-Droid signs with its own key; Flathub signs its repository itself.

## AI-generated code

Parts of this repository were written with an AI assistant. Some stores now have rules about
this — notably Flathub, which requires disclosure and does not accept AI-written manifests or
submission pull requests (see [flathub.md](flathub.md#before-you-start)). Check each store's
current policy before submitting.
