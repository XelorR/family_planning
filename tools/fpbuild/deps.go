package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Системные пакеты нужны только для Linux-сборки на этой же машине (cgo: Wayland, X11,
// EGL, GLES, xkbcommon, Xcursor, заголовки Vulkan — по инструкции gioui.org/doc/install/linux)
// и для flatpak (flatpak-builder). Проверяется наличие, а не имя пакета: когда всё есть,
// sudo не вызывается. Не больше одного вопроса и одного вызова sudo за запуск.

var linuxReqs = []string{"cmd:gcc", "hdr:libc", "cmd:pkg-config",
	"pc:wayland-client", "pc:wayland-cursor", "pc:wayland-egl",
	"pc:x11", "pc:x11-xcb", "pc:xcursor", "pc:xkbcommon", "pc:xkbcommon-x11",
	"pc:egl", "pc:glesv2", "hdr:vulkan"}

var flatpakReqs = []string{"cmd:flatpak", "cmd:flatpak-builder"}

func tryCompile(header string) bool {
	if !lookPath("gcc") {
		return false
	}
	c := exec.Command("gcc", "-x", "c", "-", "-c", "-o", os.DevNull)
	c.Stdin = strings.NewReader("#include <" + header + ">\nint main(void){return 0;}\n")
	return c.Run() == nil
}

func reqOK(r string) bool {
	switch {
	case strings.HasPrefix(r, "cmd:"):
		return lookPath(r[4:])
	case strings.HasPrefix(r, "pc:"):
		// --cflags --libs, а не --exists: так ловятся и зависимости .pc (например, libffi у wayland)
		return lookPath("pkg-config") && exec.Command("pkg-config", "--cflags", "--libs", r[3:]).Run() == nil
	case r == "hdr:libc":
		return tryCompile("stdlib.h")
	case r == "hdr:vulkan":
		return tryCompile("vulkan/vulkan.h")
	}
	return false
}

// pkgFor — пакеты для требования. Fedora и openSUSE ставят модули pkg-config по
// capability pkgconfig(имя) — без угадывания имён пакетов.
func pkgFor(pm, r string) []string {
	switch {
	case r == "cmd:gcc":
		return []string{"gcc"}
	case r == "cmd:flatpak":
		return []string{"flatpak"}
	case r == "cmd:flatpak-builder":
		return []string{"flatpak-builder"}
	case r == "hdr:libc":
		switch pm {
		case "apt":
			return []string{"libc6-dev"}
		case "pacman":
			return []string{"glibc"}
		}
		return []string{"glibc-devel"}
	case r == "hdr:vulkan":
		if pm == "apt" {
			return []string{"libvulkan-dev"}
		}
		return []string{"vulkan-headers"}
	case r == "cmd:pkg-config":
		return map[string][]string{"apt": {"pkg-config"}, "pacman": {"pkgconf"}, "dnf": {"pkgconf-pkg-config"}, "zypper": {"pkgconf-pkg-config"}}[pm]
	case strings.HasPrefix(r, "pc:") && (pm == "dnf" || pm == "zypper"):
		return []string{"pkgconfig(" + r[3:] + ")"}
	case pm == "apt":
		return map[string][]string{
			"pc:wayland-client": {"libwayland-dev", "libffi-dev"}, "pc:wayland-cursor": {"libwayland-dev"}, "pc:wayland-egl": {"libwayland-dev"},
			"pc:x11": {"libx11-dev"}, "pc:x11-xcb": {"libx11-xcb-dev"}, "pc:xcursor": {"libxcursor-dev"},
			"pc:xkbcommon": {"libxkbcommon-dev"}, "pc:xkbcommon-x11": {"libxkbcommon-x11-dev"},
			"pc:egl": {"libegl-dev"}, "pc:glesv2": {"libgles-dev"}}[r]
	case pm == "pacman":
		return map[string][]string{
			"pc:wayland-client": {"wayland"}, "pc:wayland-cursor": {"wayland"}, "pc:wayland-egl": {"wayland"},
			"pc:x11": {"libx11"}, "pc:x11-xcb": {"libx11"}, "pc:xcursor": {"libxcursor"},
			"pc:xkbcommon": {"libxkbcommon"}, "pc:xkbcommon-x11": {"libxkbcommon-x11"},
			"pc:egl": {"libglvnd", "mesa"}, "pc:glesv2": {"libglvnd", "mesa"}}[r]
	}
	return nil
}

func osRelease() map[string]string {
	m := map[string]string{}
	path := os.Getenv("FP_OS_RELEASE") // только для тестов
	if path == "" {
		path = "/etc/os-release"
	}
	f, err := os.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok {
			m[k] = strings.Trim(v, `"'`)
		}
	}
	return m
}

func detectPM() string {
	r := osRelease()
	for _, w := range strings.Fields(r["ID"] + " " + r["ID_LIKE"]) {
		switch {
		case w == "debian" || w == "ubuntu":
			if lookPath("apt-get") {
				return "apt"
			}
		case w == "fedora" || w == "rhel" || w == "centos":
			if lookPath("dnf") {
				return "dnf"
			}
		case strings.HasPrefix(w, "opensuse") || w == "suse" || w == "sles":
			if lookPath("zypper") {
				return "zypper"
			}
		case w == "arch" || w == "cachyos" || w == "manjaro" || w == "endeavouros":
			if lookPath("pacman") {
				return "pacman"
			}
		}
	}
	for _, c := range [][2]string{{"apt-get", "apt"}, {"dnf", "dnf"}, {"zypper", "zypper"}, {"pacman", "pacman"}} {
		if lookPath(c[0]) {
			return c[1]
		}
	}
	return "unknown"
}

func installCmd(pm string, pkgs []string) string {
	s := ""
	if os.Geteuid() != 0 {
		s = "sudo "
	}
	q := ""
	for _, p := range pkgs {
		if strings.ContainsAny(p, "()") {
			q += " '" + p + "'"
		} else {
			q += " " + p
		}
	}
	switch pm {
	case "apt":
		return s + "apt-get update && " + s + "env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends" + q
	case "dnf":
		return s + "dnf install -y" + q
	case "zypper":
		return s + "zypper --non-interactive install --no-recommends" + q
	case "pacman":
		return s + "pacman -S --needed --noconfirm" + q
	}
	return ""
}

// checkSystemDeps — до всех шагов: что нужно на этой машине, что из этого нет,
// одна команда установки и один вопрос.
func (b *Build) checkSystemDeps() {
	if runtime.GOOS != "linux" {
		return
	}
	need := map[string][]string{} // шаг → требования
	for _, t := range b.plan.Targets {
		if t.OS == Linux && t.Arch == runtime.GOARCH && b.containerFor(t) == "" {
			need[t.String()] = linuxReqs
		}
	}
	for _, p := range b.plan.Pkgs {
		if p.Format == "flatpak" {
			need[p.String()] = flatpakReqs
		}
	}
	var missing []string
	seen := map[string]bool{}
	for _, reqs := range need {
		for _, r := range reqs {
			if !seen[r] {
				seen[r] = true
				if !reqOK(r) {
					missing = append(missing, r)
				}
			}
		}
	}
	if len(missing) == 0 {
		return
	}
	pm := detectPM()
	var pkgs []string
	pseen := map[string]bool{}
	for _, r := range missing {
		for _, p := range pkgFor(pm, r) {
			if !pseen[p] {
				pseen[p] = true
				pkgs = append(pkgs, p)
			}
		}
	}
	name := osRelease()["PRETTY_NAME"]
	if name == "" {
		name = "Linux"
	}
	warnf("%s: не хватает компонентов сборки: %s", name, strings.Join(missing, " "))
	cmd := installCmd(pm, pkgs)
	if cmd == "" || len(pkgs) == 0 {
		warnf("Менеджер пакетов не распознан. Установите эквиваленты вручную (pc: — модуль pkg-config, hdr: — заголовки C).")
	} else {
		fmt.Fprintf(os.Stderr, "  Будет выполнено (один раз, с правами администратора):\n    %s\n", cmd)
		ok := b.O.InstallDeps
		if !ok && isTerminal(os.Stdin) {
			fmt.Fprint(os.Stderr, "  Установить сейчас? [y/N] ")
			ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			ans = strings.ToLower(strings.TrimSpace(ans))
			ok = strings.HasPrefix(ans, "y") || strings.HasPrefix(ans, "д")
		}
		if ok {
			if os.Geteuid() != 0 && !lookPath("sudo") {
				warnf("Нет sudo. Выполните команду выше от root и запустите сборку снова.")
			} else {
				c := exec.Command("bash", "-c", cmd)
				c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stderr, os.Stderr
				if err := c.Run(); err != nil {
					warnf("Установка завершилась с ошибкой.")
					if pm == "pacman" {
						warnf("На Arch/CachyOS частая причина — устаревшая база пакетов: выполните «sudo pacman -Syu» и повторите.")
					}
				}
			}
		} else {
			warnf("Установка пропущена. Выполните команду выше сами или запустите с --install-system-deps.")
		}
	}
	for step, reqs := range need {
		var still []string
		for _, r := range reqs {
			if !reqOK(r) {
				still = append(still, r)
			}
		}
		if len(still) > 0 {
			b.depsFail[step] = "нет системных компонентов: " + strings.Join(still, " ")
		}
	}
}
