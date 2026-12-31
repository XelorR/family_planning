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

// saveDirs — «Загрузки» из ~/.config/user-dirs.dirs (на русской системе это ~/Загрузки),
// затем ~/Downloads и домашняя папка.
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

// printPDF открывает лист в программе просмотра PDF по умолчанию: печать — оттуда,
// через системный диалог (выбор принтера, двусторонняя печать и т. п.).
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
	return errors.New("Не найдена программа для открытия PDF (xdg-open). Файл: " + path)
}

func printHint() string {
	return "Лист открыт в программе просмотра PDF — напечатайте его оттуда (Ctrl+P), масштаб 100 %."
}
