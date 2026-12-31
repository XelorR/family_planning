//go:build !linux && !windows && !android

package main

import (
	"errors"
	"os"
)

func saveDirs() []string {
	home, _ := os.UserHomeDir()
	return []string{home}
}

func afterSave(string) {}

func printPDF(path, _ string, _ bool) error {
	return errors.New("Печать на этой платформе не поддерживается. Файл: " + path)
}

func printHint() string { return "" }
