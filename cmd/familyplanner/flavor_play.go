//go:build play

package main

// Google Play build: no "All files access" (Google allows it only for file managers
// and similar apps), so data lives in the app's internal folder, and devices
// stay in sync through the self-hosted sync server.
const playFlavor = true
