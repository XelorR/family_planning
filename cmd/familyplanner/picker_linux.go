//go:build linux && !android

package main

import (
	"errors"
	"os/exec"
	"strings"
)

// На Linux системный диалог выбора папки — zenity (GNOME) или kdialog (KDE), если они есть.
// Иначе путь вводится вручную.
func pickerAvailable() bool { return pickerCmd() != nil }

func folderHint() string { return "/home/…/Sync/Семья" }

func pickerCmd() []string {
	if p, err := exec.LookPath("zenity"); err == nil {
		return []string{p, "--file-selection", "--directory", "--title=Папка данных семейного планировщика"}
	}
	if p, err := exec.LookPath("kdialog"); err == nil {
		return []string{p, "--getexistingdirectory", ".", "--title", "Папка данных семейного планировщика"}
	}
	return nil
}

func pickFolder() (string, error) {
	c := pickerCmd()
	if c == nil {
		return "", errors.New("системный диалог недоступен — введите путь вручную")
	}
	out, err := exec.Command(c[0], c[1:]...).Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return "", nil // «Отмена»
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}
