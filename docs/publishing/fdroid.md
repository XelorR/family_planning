# Publishing on F-Droid

F-Droid builds the app **from source on its own build server** and signs it with its own
key. You do not upload an APK; you add a build recipe (“metadata”) to the
[fdroiddata](https://gitlab.com/fdroid/fdroiddata) repository through a GitLab merge request.
The recipe for this app is ready in [`packaging/fdroid/app.familyplanner.yml`](../../packaging/fdroid/app.familyplanner.yml).

F-Droid documentation: [Submitting to F-Droid: Quick Start Guide](https://f-droid.org/docs/Submitting_to_F-Droid_Quick_Start_Guide/),
[Build Metadata Reference](https://f-droid.org/docs/Build_Metadata_Reference/),
[Inclusion Policy](https://f-droid.org/docs/Inclusion_Policy/).

## What is already prepared in the repository

- GPL-3.0-only license, public source at https://github.com/xelorr/family_planning.
- An F-Droid build flavor: `./build.sh --fdroid --no-tests` produces
  `dist/fdroid/FamilyPlanner-<version>-unsigned.apk`, using the SDK/NDK provided by the build
  server (`ANDROID_HOME`, `ANDROID_NDK_HOME`) and its JDK.
- No proprietary libraries, no trackers, no Google services.
- Store texts and icon in `fastlane/metadata/android/<locale>/` (title, short and full
  description, changelogs by versionCode, `images/icon.png`). F-Droid reads them from the
  tagged source automatically.

## One-time submission

1. **Prepare the source.**
   - Add phone screenshots to `fastlane/metadata/android/en-US/images/phoneScreenshots/`
     (`1.png`, `2.png`, …; see [screenshots](../screenshots/README.md)). Optional: the same
     for `ru-RU`, and `featureGraphic.png` (1024×500).
   - Check `VERSION`, the changelog `fastlane/metadata/android/*/changelogs/<versionCode>.txt`
     and the `Builds` entry in `packaging/fdroid/app.familyplanner.yml`
     (`versionName`, `versionCode`, `commit: v<version>`).
   - Tag and push: `git tag -a v0.2.0 -m "0.2.0" && git push --tags`.
2. **Check the build locally (recommended).** On a Linux machine with the Android SDK:
   ```
   export ANDROID_HOME=~/Android/Sdk ANDROID_NDK_HOME=$ANDROID_HOME/ndk/27.2.12479018
   git clone https://github.com/xelorr/family_planning /tmp/fp && cd /tmp/fp
   git checkout v0.2.0 && ./build.sh --fdroid --no-tests
   ```
   The APK must appear in `dist/fdroid/`.
3. **Create a GitLab account** and fork https://gitlab.com/fdroid/fdroiddata.
4. **Add the recipe:**
   ```
   git clone https://gitlab.com/<you>/fdroiddata && cd fdroiddata
   git checkout -b app.familyplanner
   cp /path/to/family_planning/packaging/fdroid/app.familyplanner.yml metadata/
   ```
   Remove the comment lines at the top if you like (F-Droid's tools drop comments anyway).
5. **Lint and test with fdroidserver** (optional but it saves review rounds):
   ```
   sudo apt install fdroidserver        # or: pip install fdroidserver
   fdroid readmeta
   fdroid rewritemeta app.familyplanner # normalizes the file format
   fdroid lint app.familyplanner
   fdroid build -v -l app.familyplanner # needs the Android SDK; the MR pipeline also builds it
   ```
6. **Commit and open the merge request:**
   ```
   git add metadata/app.familyplanner.yml
   git commit -m "New app: Family Planner"
   git push -u origin app.familyplanner
   ```
   Open a merge request to `fdroid/fdroiddata` `master`, choose the **App inclusion**
   template and tick its checklist. The GitLab CI pipeline of the MR builds the app; fix
   anything it reports.
7. **Review.** Reviewers may ask for changes. Likely topics for this app:
   - the build downloads the pinned Go toolchain from go.dev (sha256-verified) and `gogio`
     via `go install` — explain that both are pinned in `tools.lock`/`go.sum`; if they ask
     for a different approach, adjust the `sudo:`/`prebuild:` lines of the recipe;
   - the build server's Debian image may not offer `openjdk-17-jdk-headless` any more; then
     switch the `sudo:` line to the JDK it offers (e.g. `openjdk-21-jdk-headless`);
   - `MANAGE_EXTERNAL_STORAGE`: explain it is needed so that the data folder is a normal
     folder shared with Syncthing.
8. **After the merge** the app is built in the next build cycle and appears in the F-Droid
   client, typically within a few days.

## Updating

Because the versionCode is computed from `VERSION` and is not written in any source file,
F-Droid's update checker cannot detect new versions automatically (the recipe uses
`AutoUpdateMode: None` and `UpdateCheckMode: None`). Each release is a small merge request:

1. In this repository: follow the [release checklist](README.md#release-checklist-every-release)
   (new `VERSION`, changelogs `changelogs/<versionCode>.txt`, tag `vX.Y.Z`, push).
2. In your fdroiddata fork (`git pull upstream master` first):
   - add a new entry to `Builds` (copy the last one and change `versionName`,
     `versionCode` and `commit`);
   - update `CurrentVersion` and `CurrentVersionCode`.
3. Commit (`Update Family Planner to 0.3.0`), push, open the merge request. After the merge
   the update ships with the next build cycle.

Keep `packaging/fdroid/app.familyplanner.yml` in this repository in sync with what is in
fdroiddata, so the next update starts from the right file.

### Optional later: your own signature

F-Droid can publish APKs signed with **your** key if its build is bit-for-bit identical to
yours (reproducible builds; recipe fields `Binaries:` and `AllowedAPKSigningKeys:`). Then
users can switch between the GitHub APK and the F-Droid APK without reinstalling. This needs
a verified reproducible build first; see the F-Droid docs on
[Reproducible Builds](https://f-droid.org/docs/Reproducible_Builds/).
