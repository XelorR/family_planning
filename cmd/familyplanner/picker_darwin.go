//go:build darwin && !ios

package main

import (
	"errors"
	"os/exec"
	"strings"
)

func pickerAvailable() bool { return true }

func folderHint() string { return T("/Users/…/Sync/Family") }

// The standard macOS dialog via AppleScript. The title is passed as an argument
// (argv) rather than spliced into the script text, so quotes in a translation break nothing
// and UTF-8 arrives intact (unlike system attribute).
func pickFolder() (string, error) {
	cmd := exec.Command("osascript",
		"-e", "on run argv",
		"-e", "POSIX path of (choose folder with prompt (item 1 of argv))",
		"-e", "end run",
		T("Family planner data folder"))
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return "", nil // "Cancel"
	}
	if err != nil {
		return "", errors.New(T("could not open the folder dialog — enter the path manually"))
	}
	return strings.TrimRight(strings.TrimSpace(string(out)), "/"), nil
}
