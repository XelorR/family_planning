# Family Planner — user guide

This guide describes everything the app can do in version 0.2. Screenshots are listed in
[screenshots/README.md](screenshots/README.md); each section names the screenshot that
belongs to it (`📷 file.png`). Shortcuts are written for Linux/Windows; on macOS use ⌘
instead of Ctrl.

- [First start](#first-start)
- [The main window](#the-main-window)
- [Creating events](#creating-events)
- [Editing events](#editing-events)
- [Members](#members)
- [Days and navigation](#days-and-navigation)
- [Printing and PDF](#printing-and-pdf)
- [Settings](#settings)
- [Language](#language)
- [Syncing between devices](#syncing-between-devices)
- [Data files](#data-files)
- [Keyboard and gesture reference](#keyboard-and-gesture-reference)
- [Troubleshooting](#troubleshooting)
- [Not implemented yet](#not-implemented-yet)

## First start

The calendar opens immediately on **today**, scrolled to the current hour, with four
default members: Dad, Mom, Son, Daughter (names are created in the interface language and
can be renamed).

Until you choose a data folder, a thin amber line under the toolbar says *“Not saved:
changes are kept only until the app is closed”* with a **Choose folder…** button. You can
plan right away; when you choose a folder, everything you did in the meantime is moved
into it (files that already exist there are never overwritten).

📷 `first-start.png`

- **Desktop:** the folder dialog is the system one (GTK/zenity or KDE/kdialog on Linux,
  the standard dialogs on Windows and macOS). If none is available, type the path in
  *Settings → Data folder*.
- **Android (APK / F-Droid build):** the app asks for *All files access* once, so that the
  same folder is visible to Syncthing; the permission survives reboots.
- **Android (Google Play build):** there is no folder choice — data lives inside the app,
  and devices are kept in sync by [real-time sync](#syncing-between-devices).

## The main window

📷 `main-desktop.png`, `main-phone.png`

From top to bottom:

1. **Toolbar** — `‹` *Today* `›`, the date, *Undo*, *Redo*, *↔ Rotate*, *Members*,
   *Print*, *Settings*. On a narrow window (phone) it wraps into three rows.
2. **Member checkboxes** — who takes part in this day (see [Members](#members)).
3. **Banner** — read-only reasons, errors and short notices (e.g. *Data updated from
   another device*).
4. **The grid** — a column per present member, a time ruler on the left, a purple “now” line
   on today. Alternate columns are shaded; whole hours have solid lines.
5. **Bottom bar** — appears when an event is selected (title, time, members, *Rename*,
   *Delete*) or while a title is being typed.

**↔ Rotate** swaps the axes: time runs left to right and members become rows. The choice is
remembered on this device.

The grid always fills the window: members share the width equally (a column is never
narrower than 44 dp — beyond that the grid scrolls sideways), and the time axis stretches
when the whole day fits, otherwise it scrolls.

## Creating events

📷 `create-frame.png`, `create-title-phone.png`

- **Mouse:** press on an empty cell and drag diagonally. The frame snaps to 15-minute slots
  and covers every column it crosses. Release, type the title, press **Enter** (or
  *Save*). **Esc**, *Cancel* or a click elsewhere cancels; an empty title also cancels.
- **Touch:** long-press an empty cell until the frame appears, then drag. Lift the finger,
  type the title. The title bar stays pinned right above the on-screen keyboard; when the
  keyboard leaves little room, the toolbar and member checkboxes are hidden until you
  finish, and the grid scrolls so the new frame stays visible.

A frame over several **adjacent** columns creates **one** shared event (e.g. *Breakfast*
for the whole family). An event can also include **non-adjacent** members (added with the
edge handles, see below); it is then drawn as several parts joined by a thin line, and
editing any part changes the whole event.

## Editing events

📷 `edit-handles.png`, `overlap.png`

| What | Mouse | Touch |
|---|---|---|
| Select | click | tap |
| Move in time / to other members | drag the body | select, then drag |
| Change start / end | drag the top / bottom edge | select, then drag the edge |
| Add / remove members | drag the left / right edge of a part | select, then drag the edge |
| Rename | double-click, **F2** or *Rename* | tap the selected event again, or *Rename* |
| Delete | **Delete** / **Backspace** or *Delete* | *Delete* in the bottom bar |

- Long-pressing an unselected event selects it and starts moving it right away.
- The minimum length is one slot (15 minutes).
- **Overlaps:** if one member has two events at the same time (travel time included), both
  are outlined in amber and the bottom bar says *overlaps with another activity*. Saving is
  never blocked — it is a warning, not an error.
- **Travel time** (`travelBefore` / `travelAfter`, minutes) is drawn as light stripes before
  and after the block. **Icons**, **who helps whom** and **notes** are shown on screen and
  on the printed sheet. In this version these four fields can only be set in the day's
  JSON file (see [Data files](#data-files)); an editing form is planned.
- **Undo / Redo:** every change (create, move, resize, rename, delete, member and column
  changes) can be undone with **Ctrl+Z** and redone with **Ctrl+Shift+Z** or **Ctrl+Y**, or
  with the toolbar buttons. History belongs to the open day and is cleared when you switch
  days or restart.

Event icons available in the JSON `icon` field: `school`, `sport`, `food`, `sleep`, `car`
(travel), `music`, `doctor`, `shop`, `walk`, `work`, `home`, `star` (important). They look
the same on screen, in the preview and in the PDF.

## Members

📷 `members-panel.png`

- **Checkboxes above the grid** choose who takes part in the current day. Unchecking a
  member hides their column and their events for that day, but **deletes nothing** —
  check them again and everything is back. Absent members are not printed.
- **Column order** — drag a column header left or right. The order is saved per day.
- **Members panel** (toolbar → *Members*): rename (edit the name and press **Enter**), add a
  new member, **Archive** (hides the member from new days; their existing events and days
  are kept) and **Restore**.

A new day starts with all active (non-archived) members.

## Days and navigation

- `‹` / `›` or **PageUp** / **PageDown** — previous / next day. *Today* jumps back to today.
- Each day is stored separately; opening a day that has no file yet shows an empty day with
  all active members (the file is created on the first change).
- Today opens scrolled to one hour before now; other days open at the start of the
  configured range.

## Printing and PDF

📷 `print-portrait.png`, `print-landscape.png`, `print-blank.png`

Toolbar → **Print** (or **Ctrl+P**) opens a preview that shows exactly the lines and text
that will go into the PDF.

- **Portrait** — members in columns; **Landscape** — members in rows. The last choice is
  remembered on this device.
- The sheet is always exactly **one A4 page**, black lines and text on white, with the
  weekday and date in the header, a checkbox for every event and space for notes at the
  bottom. The grid is split equally between the present members.
- **Long labels are never cut.** If a label does not fit, the block gets a number and the
  full text — time, title, members, who helps whom, travel time and the note — goes to a
  footnote. Narrow tall blocks get a rotated label. If even the footnotes do not fit, the
  sheet says how many are missing.
- **Blank template** — the grid with the selected members and no events.
- **Save PDF** — Linux: your Downloads folder (from `user-dirs.dirs`); Windows: Downloads;
  macOS: Downloads; Android 10+: the shared *Download* folder (via MediaStore, no
  permission needed), older Android: *Download* if file access was granted, otherwise the
  app folder `Android/data/app.familyplanner/files/Documents`.
- **Print…** — Linux, Windows and macOS open the sheet in the default PDF viewer; print
  from there at 100 % / “Actual size”. Android opens the system print dialog, which also
  offers “Save as PDF”.
- The PDF embeds a subset of DejaVu Sans and vector icons and is deterministic: the same
  data gives a byte-identical file on every platform.

## Settings

📷 `settings.png`

- **Data folder** — the folder synced by Syncthing (path field, *Apply*, *Choose…*). *Now:*
  shows the active folder; “(inside the app)” means the private folder used for real-time
  sync without a chosen folder. Not shown in the Google Play build.
- **Real-time sync** — see [Syncing between devices](#syncing-between-devices).
- **Day grid** — start and end hours (0–24). Shared by the whole family (`settings.json`).
  Events outside the range are not lost: the grid expands to whole hours around them.
- **Time format** — 12-hour with AM/PM (default; “3 PM” is easier for children) or 24-hour.
  Shared by the family; applies to the screen, footnotes and printing.
- **Language** — see below.
- **About** — version, cold-start time (to the first frame), and on Linux a keyboard
  diagnostic line (Wayland/X11, desktop, running input method such as fcitx5 or IBus) to
  help when a non-Latin layout types Latin letters.

## Language

📷 `settings-language.png`

Three buttons: **As in the system (…)**, **English**, **Русский**. The choice is stored on the
device (`config.json`, not synced).

*As in the system* works like this:

| System language | Interface |
|---|---|
| Russian (`ru`, `ru_RU.UTF-8`, `ru-RU`, …) | Russian |
| English (any region) | English |
| Anything else — Spanish, Vietnamese, German, Chinese, … | **English (fallback)** |
| Not detectable, `C` / `POSIX` | English |

When the fallback is in effect, Settings shows a note such as *“The system language
(es-ES) has no translation yet, so ‘As in the system’ uses English.”* An explicit
*English*/*Русский* choice always wins over the system language, and an unknown value in
`config.json` is treated as *As in the system*.

Where the system language comes from: Linux — `LANGUAGE` (first entry), `LC_ALL`,
`LC_MESSAGES`, `LANG`; Windows — the display language (`GetUserPreferredUILanguages`), then
the regional format; macOS — the first preferred language; Android — `Locale.getDefault()`.

## Syncing between devices

### Syncthing (folder sync)

Choose the same Syncthing folder on every device. Writes are atomic (temp file + rename),
changes from other devices are picked up within about 2 seconds, and a damaged or newer
file is never overwritten — that day opens read-only with an explanation. Add
`(?d)~fp-*.tmp` to `.stignore`.

### Real-time sync (your own server)

📷 `sync-create.png`, `sync-connected.png`

1. Run the server — on Linux simply `./build.sh --install-server` (see
   [sync-server.md](sync-server.md)). It prints a **server code**.
2. First device: *Settings → Real-time sync*, paste the server code, press **Create
   family**. The app generates a family key and shows the **family code** with *Copy code*.
3. Every other device: paste the **family code**, press **Connect**.
4. The status line shows the state (connecting / online / offline / error), the last
   exchange and how many edits are not sent yet. *Disconnect* turns sync off on this
   device; data stays local.

How it works: every field of every event, member and setting is a separate register
(CRDT, last writer wins per field), so concurrent edits of different fields on two devices
are both kept. Data is encrypted on the device with AES-256-GCM; the connection is TLS 1.3
with the server's key pinned in the code; the server stores only ciphertext. **The family
code is a secret** — anyone with it can read and change the plan.

Real-time sync complements Syncthing: changes made to the files by Syncthing or by hand are
sent too. Without a chosen folder, enabling sync moves the data into the app's private
folder.

## Data files

All files are human-readable JSON with a `schema` field (current schema: 1):

```
<data folder>/
  people.json          members: [{id, name, archived?}]
  settings.json        {dayStart, dayEnd, step, clock24?}   (minutes since midnight)
  days/2027-01-01.json one file per day
```

A day file:

```json
{
  "schema": 1,
  "date": "2027-01-01",
  "people": ["papa", "mama", "son", "daughter"],
  "events": [
    {
      "id": "e…",
      "title": "Music school",
      "start": 960,
      "end": 1050,
      "people": ["son"],
      "icon": "music",
      "travelBefore": 20,
      "travelAfter": 20,
      "help": {"from": "papa", "to": "son"},
      "note": "take the sheet music"
    }
  ]
}
```

- `people` at the day level is the list of present members **in column order**.
- `start`/`end` are minutes since midnight; `end` is exclusive.
- `icon`, `travelBefore`, `travelAfter`, `help`, `note` are optional.
- Local, per-device settings (data folder, rotation, last print orientation, language,
  sync code) live in `config.json` in the app's private folder and are not synced.

## Keyboard and gesture reference

| Action | Keys / gesture |
|---|---|
| New event | drag a frame (mouse) / long press + drag (touch) |
| Save / cancel title | Enter / Esc |
| Rename selected | F2, double-click, second tap |
| Delete selected | Delete, Backspace |
| Undo / redo | Ctrl+Z / Ctrl+Shift+Z, Ctrl+Y |
| Previous / next day | PageUp / PageDown |
| Print preview | Ctrl+P |
| Close panel / clear selection | Esc |
| Scroll | mouse wheel (horizontal wheel/touchpad sideways; in the rotated view the wheel scrolls time) / swipe |

## Troubleshooting

- **The banner says changes to this day are not saved** — the day file is damaged or was
  written by a newer version of the app. It is never overwritten; fix or restore the file (Syncthing keeps versions in `.stversions`).
- **Linux: Cyrillic layout types Latin letters** — see *Settings → About*: if an input
  method (fcitx5, IBus) manages layouts, let the compositor/X server switch layouts instead,
  or add the layout there.
- **Sync shows an error** — see the table in
  [sync-server.md](sync-server.md#troubleshooting) (certificate fingerprint, access token,
  family key, storage limit).
- **PDF does not open** — no PDF viewer is installed (Linux needs `xdg-open`); the file is
  still saved and its path is shown.

## Not implemented yet

- Member presets (“Whole family”, “Vacation for two”).
- A form for icon, travel time, who-helps-whom and note (JSON only for now).
- Auto-scroll at the edge while dragging.
- Recurring templates and a backlog of wishes (the fields `template` and `backlog` are
  reserved in the file format).
