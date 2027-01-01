//go:build linux && !android

package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// saveDirs: the Downloads folder from ~/.config/user-dirs.dirs (its name is localized
// on non-English systems), then ~/Downloads and the home folder.
func saveDirs() []string {
	home, _ := os.UserHomeDir()
	var dirs []string
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	if f, err := os.Open(filepath.Join(cfg, "user-dirs.dirs")); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if v, ok := strings.CutPrefix(line, "XDG_DOWNLOAD_DIR="); ok {
				v = strings.Trim(v, `"`)
				v = strings.Replace(v, "$HOME", home, 1)
				if filepath.IsAbs(v) && v != home {
					dirs = append(dirs, v)
				}
			}
		}
		f.Close()
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, "Downloads"), home)
	}
	return dirs
}

func afterSave(string) {}

func platformSave(string, []byte) (string, bool, error) { return "", false, nil }

// printPDF opens the sheet in the default PDF viewer; printing is done from there
// through the system dialog (printer choice, duplex and so on).
func printPDF(path, _ string, _ bool) error {
	for _, c := range [][]string{{"xdg-open", path}, {"gio", "open", path}} {
		if p, err := exec.LookPath(c[0]); err == nil {
			cmd := exec.Command(p, c[1:]...)
			if err := cmd.Start(); err == nil {
				go cmd.Wait()
				return nil
			}
		}
	}
	return errors.New(T("No program to open the PDF (xdg-open). File:") + " " + path)
}

func printHint() string {
	return T("The sheet is open in the PDF viewer — print it from there (Ctrl+P), scale 100%.")
}
