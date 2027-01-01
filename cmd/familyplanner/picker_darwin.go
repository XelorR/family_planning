//go:build darwin && !ios

package main

import (
	"errors"
	"os/exec"
	"strings"
)

func pickerAvailable() bool { return true }

func folderHint() string { return T("/Users/…/Sync/Family") }

// Стандартный диалог macOS через AppleScript. Заголовок передаётся аргументом
// (argv), а не вставляется в текст скрипта — кавычки в переводе ничего не сломают,
// и UTF-8 доходит без искажений (в отличие от system attribute).
func pickFolder() (string, error) {
	cmd := exec.Command("osascript",
		"-e", "on run argv",
		"-e", "POSIX path of (choose folder with prompt (item 1 of argv))",
		"-e", "end run",
		T("Family planner data folder"))
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return "", nil // «Отменить»
	}
	if err != nil {
		return "", errors.New(T("could not open the folder dialog — enter the path manually"))
	}
	return strings.TrimRight(strings.TrimSpace(string(out)), "/"), nil
}
