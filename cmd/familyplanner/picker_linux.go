//go:build linux && !android

package main

import (
	"errors"
	"os/exec"
	"strings"
)

// On Linux the system folder picker is zenity (GNOME) or kdialog (KDE), if available.
// Otherwise the path is typed in manually.
func pickerAvailable() bool { return pickerCmd() != nil }

func folderHint() string { return T("/home/…/Sync/Family") }

func pickerCmd() []string {
	if p, err := exec.LookPath("zenity"); err == nil {
		return []string{p, "--file-selection", "--directory", "--title=" + T("Family planner data folder")}
	}
	if p, err := exec.LookPath("kdialog"); err == nil {
		return []string{p, "--getexistingdirectory", ".", "--title", T("Family planner data folder")}
	}
	return nil
}

func pickFolder() (string, error) {
	c := pickerCmd()
	if c == nil {
		return "", errors.New(T("no system dialog — enter the path manually"))
	}
	out, err := exec.Command(c[0], c[1:]...).Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return "", nil // "Cancel"
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}
