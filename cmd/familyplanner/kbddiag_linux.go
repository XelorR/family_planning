//go:build linux && !android

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// keyboardDiag — сведения для разбора проблемы «переключаю раскладку, а вводится латиница».
// Gio получает символы от xkb (раскладку переключает сам композитор/X-сервер). Если
// раскладками управляет метод ввода (fcitx5, IBus), программа без его поддержки видит
// только базовую раскладку — это главный подозреваемый.
func keyboardDiag() string {
	env := func(k string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return "—"
	}
	backend := "X11"
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		backend = "Wayland"
	}
	var ims []string
	seen := map[string]bool{}
	procs, _ := filepath.Glob("/proc/[0-9]*/comm")
	for _, p := range procs {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(b))
		for _, im := range []string{"fcitx5", "fcitx", "ibus-daemon", "kime", "uim-xim"} {
			if name == im && !seen[im] {
				seen[im] = true
				ims = append(ims, im)
			}
		}
	}
	running := "не найден"
	if len(ims) > 0 {
		running = strings.Join(ims, ", ")
	}
	return fmt.Sprintf("Клавиатура: окно через %s · сессия %s · окружение %s · метод ввода: %s · "+
		"GTK_IM_MODULE=%s QT_IM_MODULE=%s XMODIFIERS=%s",
		backend, env("XDG_SESSION_TYPE"), env("XDG_CURRENT_DESKTOP"), running,
		env("GTK_IM_MODULE"), env("QT_IM_MODULE"), env("XMODIFIERS"))
}
