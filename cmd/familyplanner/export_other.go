//go:build !linux && !windows && !android && !darwin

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

func platformSave(string, []byte) (string, bool, error) { return "", false, nil }

func printPDF(path, _ string, _ bool) error {
	return errors.New(T("Printing is not supported on this platform. File:") + " " + path)
}

func printHint() string { return "" }
