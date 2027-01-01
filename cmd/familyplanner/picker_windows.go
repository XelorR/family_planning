//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

func pickerAvailable() bool { return true }

func folderHint() string { return T(`C:\Users\…\Sync\Family`) }

// The standard Windows dialog via PowerShell: no extra dependencies.
// It takes about a second to open, but is only needed during first setup.
// The dialog title is passed through an environment variable, so quotes and
// Cyrillic in the text do not break the PowerShell command.
const psPick = `[Console]::OutputEncoding=[Text.Encoding]::UTF8;` +
	`Add-Type -AssemblyName System.Windows.Forms;` +
	`$d=New-Object System.Windows.Forms.FolderBrowserDialog;` +
	`$d.Description=$env:FP_PICK_TITLE;` +
	`if($d.ShowDialog() -eq 'OK'){[Console]::Write($d.SelectedPath)}`

func pickFolder() (string, error) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command", psPick)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "FP_PICK_TITLE="+T("Family planner data folder"))
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New(T("could not open the folder dialog — enter the path manually"))
	}
	return strings.TrimSpace(string(out)), nil
}
