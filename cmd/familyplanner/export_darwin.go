//go:build darwin && !ios

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

func saveDirs() []string {
	home, _ := os.UserHomeDir()
	return []string{filepath.Join(home, "Downloads"), home}
}

func afterSave(string) {}

func platformSave(string, []byte) (string, bool, error) { return "", false, nil }

// printPDF открывает лист в «Просмотре» (или другой программе для PDF по умолчанию).
func printPDF(path, _ string, _ bool) error {
	cmd := exec.Command("open", path)
	if err := cmd.Start(); err != nil {
		return errors.New(T("Could not open the PDF: no PDF viewer. File:") + " " + path)
	}
	go cmd.Wait()
	return nil
}

func printHint() string {
	return T("The sheet is open in Preview — print it from there (⌘P), scale 100%.")
}
