# Publishing on Google Play

The Play build is a separate flavor: `./build.sh --play` → `dist/FamilyPlanner-<version>.aab`,
signed with the **upload key** `upload.p12` from `FP_SIGNING_DIR` (created on the first run;
back it up). It does **not** request “All files access” (Google allows it only for file
managers and similar apps), so on Play the data lives inside the app and devices sync through
your [sync server](../sync-server.md) instead of a Syncthing folder.

Google documentation: [Play Console Help](https://support.google.com/googleplay/android-developer/),
[testing requirements for new personal accounts](https://support.google.com/googleplay/android-developer/answer/14151465),
[Data safety](https://support.google.com/googleplay/android-developer/answer/10787469).

## One-time setup

1. **Developer account.** Sign up at https://play.google.com/console (one-time fee, identity
   verification; a personal account is fine).
   - **Personal accounts created after 13 November 2023** must run a **closed test with at
     least 12 testers who stay opted in for 14 days in a row** before production access is
     granted. Plan for this: collect 12+ Android users (family, friends, colleagues) who will
     actually open the app during those two weeks.
2. **Create the app:** *Create app* → name *Family Planner*, default language English (US),
   *App*, *Free*, accept the declarations.
3. **Build the bundle:**
   ```
   ./build.sh --play
   ```
   The first run creates `upload.p12`/`upload.pass` in `FP_SIGNING_DIR`
   (`~/.local/share/family-planner-signing` on Linux). **Copy that folder to a safe place.**
4. **App signing:** on the first upload Play offers **Play App Signing** — accept it (Google
   keeps the app signing key; your `upload.p12` is only the upload key and can be reset if
   lost).
5. **Store listing** (*Grow users → Store presence → Main store listing*), use the texts from
   `fastlane/metadata/android/en-US/` (and add *Russian* as a translation from `ru-RU/`):
   - app name: `title.txt`; short description: `short_description.txt` (≤ 80 chars);
     full description: `full_description.txt`;
   - app icon 512×512: `fastlane/metadata/android/en-US/images/icon.png`;
   - **feature graphic 1024×500** (required; create one with the icon and the app name);
   - **phone screenshots**: at least 2 (see [screenshots](../screenshots/README.md)),
     7-inch/10-inch tablet screenshots are optional but recommended;
   - category *Productivity* (or *Lifestyle*), contact e-mail, website
     `https://github.com/xelorr/family_planning`.
6. **App content** (*Policy → App content*):
   - **Privacy policy:** `https://github.com/xelorr/family_planning/blob/master/PRIVACY.md`.
   - **Ads:** no ads.
   - **App access:** all functionality is available without an account.
   - **Content rating:** fill in the questionnaire (utility app, no user-generated public
     content, no violence) — expect the lowest rating.
   - **Target audience:** the app is for parents planning the family's day. Choose adult age
     groups (18+). Selecting ages under 13 puts the app under the Families policy with extra
     requirements.
   - **Data safety:** the app has no analytics or SDKs. Plans stay on the device unless the
     user enables sync to a server they choose; that data is end-to-end encrypted on the
     device and the developer never receives it. Read the current
     [Data safety guidance](https://support.google.com/googleplay/android-developer/answer/10787469)
     on what counts as “collected” and answer accordingly (in most cases: *no data collected
     or shared*; *data is encrypted in transit*: yes).
   - **Government app / financial features / health:** no.
7. **Internal testing (optional, fast):** *Test and release → Testing → Internal testing* →
   create a release → upload the `.aab` → release notes from
   `changelogs/<versionCode>.txt` → add your own account as a tester → install from the
   opt-in link. Check that the app starts, printing works and sync connects.
8. **Closed testing (required for new personal accounts):** *Closed testing* → create a
   track, upload the same `.aab`, add the 12+ testers (e-mail list or a Google Group), share
   the opt-in link. Keep at least 12 testers opted in for 14 consecutive days and ask them to
   use the app.
9. **Apply for production** (*Dashboard → Apply for production*), answer the questions about
   the test. After approval: *Production → Create new release* → upload (or promote the
   closed-testing release) → *Review release* → *Start rollout*. The first review can take
   several days.

## Updating

1. Follow the [release checklist](README.md#release-checklist-every-release): bump `VERSION`
   (the versionCode grows automatically), write
   `fastlane/metadata/android/{en-US,ru-RU}/changelogs/<versionCode>.txt`.
2. Build: `./build.sh --play` → `dist/FamilyPlanner-<version>.aab`.
3. Play Console → *Production* (or a testing track first) → *Create new release* → upload →
   paste the release notes (English and Russian) → *Review* → *Start rollout* (staged
   rollout, e.g. 20 %, is a good habit).
4. Optional automation with [fastlane](https://docs.fastlane.tools/actions/supply/): create a
   service account with access to the Play Console, then
   ```
   fastlane supply --aab dist/FamilyPlanner-0.3.0.aab --track production \
     --json_key ~/keys/play-service-account.json --package_name app.familyplanner \
     --metadata_path fastlane/metadata/android
   ```
   (this also uploads the texts and changelogs from `fastlane/metadata/android`).

## Keeping the app eligible

- **Target API level:** Google raises the required `targetSdk` every year (usually by
  31 August). The Android platform version is pinned in `tools.lock`
  (`android-platform`, `android-build-tools`); update it with `./build.sh --pin` after editing
  the versions, rebuild and test.
- **16 KB pages:** already handled (the build aligns native libraries for 16 KB pages).
- Keep the upload key backed up; if it is lost, request an upload key reset in Play Console
  (*Test and release → App integrity*).
