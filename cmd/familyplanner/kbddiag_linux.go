//go:build linux && !android

package main

import (
	"os"
	"path/filepath"
	"strings"
)

// keyboardDiag collects details for the "I switch the layout but get Latin letters" problem.
// Gio receives characters from xkb (the compositor/X server switches layouts). If layouts
// are managed by an input method (fcitx5, IBus), a program without support for it sees
// only the base layout, which is the main suspect.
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
	running := T("not found")
	if len(ims) > 0 {
		running = strings.Join(ims, ", ")
	}
	return F("Keyboard: window via %s · session %s · desktop %s · input method: %s · GTK_IM_MODULE=%s QT_IM_MODULE=%s XMODIFIERS=%s",
		backend, env("XDG_SESSION_TYPE"), env("XDG_CURRENT_DESKTOP"), running,
		env("GTK_IM_MODULE"), env("QT_IM_MODULE"), env("XMODIFIERS"))
}
