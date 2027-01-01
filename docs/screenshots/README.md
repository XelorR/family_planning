# Screenshots

The documentation and the store listings refer to the screenshots below. They are not
generated automatically: capture them from a real build and save them here under these
names (PNG). Use the default members, English interface, and a demo day with a few events
(breakfast for everyone, school, work, an overlap, a music lesson with travel time).

| File | What to show | Used in |
|---|---|---|
| `first-start.png` | desktop, first start, amber “Not saved” line with *Choose folder…* | user guide |
| `main-desktop.png` | desktop window with a full demo day, one event selected | README, user guide, Flathub |
| `main-phone.png` | phone, portrait, demo day | user guide, F-Droid, Play |
| `create-frame.png` | a frame being dragged across two columns | user guide |
| `create-title-phone.png` | phone with the keyboard open and the title bar above it | user guide, Play |
| `edit-handles.png` | a selected event with the mouse on an edge | user guide |
| `overlap.png` | two overlapping events highlighted in amber | user guide |
| `members-panel.png` | the Members panel | user guide |
| `print-portrait.png` | print preview, portrait, with footnotes | user guide, Flathub, Play |
| `print-landscape.png` | print preview, landscape | user guide |
| `print-blank.png` | blank template | user guide |
| `settings.png` | Settings panel | user guide |
| `settings-language.png` | Language row with the fallback note (run with `LANGUAGE=es`) | user guide |
| `sync-create.png` | Real-time sync with a server code pasted | user guide |
| `sync-connected.png` | Real-time sync, online, family code shown (blur the code!) | user guide |

Tips:

- Linux: `LANGUAGE=es ./FamilyPlanner/family-planner` shows the English fallback note
  (`LANGUAGE` is read first, so it wins over your normal `LANG`).
- Android: `adb exec-out screencap -p > main-phone.png`.
- Store sizes: Google Play phone screenshots need 2–8 images with sides between 320 and
  3840 px; Flathub shows desktop screenshots (use a 16:9 window, e.g. 1280×720).
- Copy the phone shots to `fastlane/metadata/android/en-US/images/phoneScreenshots/1.png`,
  `2.png`, … (and `ru-RU` for Russian) so F-Droid and `fastlane supply` pick them up.
- **Never publish a real family or server code** — blur or use a throwaway server.
