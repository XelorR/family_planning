# Privacy

Family Planner collects no data and contains no analytics, tracking or ads.

- Plans are stored on your device, and in the folder you choose (for example a folder
  synced by Syncthing). The developer never receives them.
- Real-time sync is off by default. If you enable it, changes are encrypted on the
  device (AES-256-GCM) with a family key that never leaves your devices, and are sent
  over TLS 1.3 to the server whose code you entered (normally your own). That server
  stores only ciphertext and cannot read your plans.
- On Android the network permission is used only for that optional sync. File access
  (in the F-Droid/APK build) is used only for the data folder you choose and for
  saving PDFs.

Contact: open an issue at https://github.com/xelorr/family_planning/issues
