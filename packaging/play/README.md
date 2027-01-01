# Google Play

Moved to [docs/publishing/google-play.md](../../docs/publishing/google-play.md).

Short version: `./build.sh --play` → `dist/FamilyPlanner-<version>.aab`, signed with the upload
key `upload.p12` in `FP_SIGNING_DIR`; enable Play App Signing; texts and icon are in
`fastlane/metadata/android/`; privacy policy: `PRIVACY.md`.
