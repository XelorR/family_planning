package main

import (
	"fmt"
	"runtime"
	"strings"
)

// Платформы и архитектуры.
const (
	Linux   = "linux"
	Windows = "windows"
	MacOS   = "macos"
	Android = "android"
	Server  = "server" // fpsync-server: сервер синхронизации (Linux, чистый Go)
)

var allPlatforms = []string{Linux, Windows, MacOS, Android, Server}

// Архитектуры, которые бывают у платформы (Android — одна «универсальная» сборка со всеми ABI).
var platformArchs = map[string][]string{
	Linux:   {"amd64", "arm64", "ppc64le"},
	Windows: {"amd64", "arm64"},
	MacOS:   {"arm64", "amd64"},
	Android: {"all"},
	Server:  {"amd64", "arm64"},
}

// Архитектура по умолчанию: самые вероятные машины сейчас.
var defaultArch = map[string]string{Linux: "amd64", Windows: "amd64", MacOS: "arm64", Android: "all", Server: "amd64"}

// Короткие имена архитектур в именах файлов.
var archLabel = map[string]string{"amd64": "x64", "arm64": "arm64", "ppc64le": "ppc64le", "all": ""}

// Форматы пакетов и платформа, к которой они относятся.
var formatPlatform = map[string]string{
	"deb": Linux, "rpm": Linux, "arch": Linux, "flatpak": Linux,
	"zip":    "", // и Windows, и macOS
	"winget": Windows, "scoop": Windows,
	"dmg": MacOS,
	"aab": Android,
}

var allFormats = []string{"deb", "rpm", "arch", "flatpak", "zip", "winget", "scoop", "dmg", "aab"}

// Target — одна сборка.
type Target struct {
	OS, Arch string
	Explicit bool // указана явно (--only/--arch/--package): невозможность собрать — ошибка, а не пропуск
}

func (t Target) String() string {
	if t.Arch == "all" {
		return t.OS
	}
	return t.OS + "-" + t.Arch
}

// Pkg — один пакет из готовой сборки.
type Pkg struct {
	Format string
	T      Target
}

func (p Pkg) String() string { return p.Format + ":" + p.T.String() }

// Options — разобранная командная строка.
type Options struct {
	Only           []string
	All            bool
	Archs          []string // пусто — по умолчанию для каждой платформы
	Formats        []string
	PackageAll     bool
	Pin            bool
	Tests          bool
	AcceptLicenses bool
	InstallDeps    bool
	FDroid         bool
	DryRun         bool
	Help           bool
}

// normArch приводит имя архитектуры к имени Go.
func normArch(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "x86-64", "x86_64", "amd64", "x64", "intel":
		return "amd64", true
	case "arm", "arm64", "aarch64", "apple":
		return "arm64", true
	case "ppc", "ppc64le", "ppc64el", "power", "powerpc":
		return "ppc64le", true
	case "all":
		return "all", true
	}
	return "", false
}

func normPlatform(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "linux":
		return Linux, true
	case "windows", "win":
		return Windows, true
	case "macos", "mac", "darwin", "osx":
		return MacOS, true
	case "android", "apk":
		return Android, true
	case "server", "fpsync-server":
		return Server, true
	}
	return "", false
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		out = append(out, f)
	}
	return out
}

// parseArgs разбирает параметры. Значения можно писать и «--x y», и «--x=y».
func parseArgs(args []string) (Options, error) {
	o := Options{Tests: true}
	value := func(i *int, name string) (string, error) {
		a := args[*i]
		if j := strings.IndexByte(a, '='); j >= 0 {
			return a[j+1:], nil
		}
		if *i+1 >= len(args) || strings.HasPrefix(args[*i+1], "--") {
			return "", fmt.Errorf("%s: нужно значение", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name := a
		if j := strings.IndexByte(a, '='); j >= 0 {
			name = a[:j]
		}
		switch name {
		case "--only":
			v, err := value(&i, name)
			if err != nil {
				return o, err
			}
			for _, p := range splitList(v) {
				n, ok := normPlatform(p)
				if !ok {
					return o, fmt.Errorf("--only: неизвестная платформа «%s» (linux, windows, macos, android, server)", p)
				}
				o.Only = append(o.Only, n)
			}
		case "--arch":
			v, err := value(&i, name)
			if err != nil {
				return o, err
			}
			for _, p := range splitList(v) {
				n, ok := normArch(p)
				if !ok {
					return o, fmt.Errorf("--arch: неизвестная архитектура «%s» (x86-64, arm, ppc, all)", p)
				}
				o.Archs = append(o.Archs, n)
			}
		case "--package":
			v, err := value(&i, name)
			if err != nil {
				return o, err
			}
			for _, p := range splitList(v) {
				p = strings.ToLower(p)
				if p == "all" {
					o.PackageAll = true
					continue
				}
				if _, ok := formatPlatform[p]; !ok {
					return o, fmt.Errorf("--package: неизвестный формат «%s» (%s)", p, strings.Join(allFormats, ", "))
				}
				o.Formats = append(o.Formats, p)
			}
		case "--package-all":
			o.PackageAll = true
		case "--all":
			o.All = true
		case "--pin":
			o.Pin = true
		case "--no-tests":
			o.Tests = false
		case "--accept-android-licenses":
			o.AcceptLicenses = true
		case "--install-system-deps":
			o.InstallDeps = true
		case "--play":
			o.Formats = append(o.Formats, "aab")
		case "--fdroid":
			o.FDroid = true
		case "--dry-run":
			o.DryRun = true
		case "-h", "--help":
			o.Help = true
		default:
			return o, fmt.Errorf("неизвестный параметр: %s", a)
		}
	}
	if o.FDroid && (len(o.Only) > 1 || len(o.Only) == 1 && o.Only[0] != Android || o.All) {
		return o, fmt.Errorf("--fdroid собирает только Android: не сочетается с --all и другими платформами")
	}
	return o, nil
}

// hostPlatform — платформа машины сборки.
func hostPlatform() string {
	switch runtime.GOOS {
	case "darwin":
		return MacOS
	case "windows":
		return Windows
	}
	return Linux
}

// Plan — что собирать и упаковывать.
type Plan struct {
	Targets []Target
	Pkgs    []Pkg
	Notes   []string // что проигнорировано (например, ppc для Windows)
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// makePlan: по умолчанию — Android и текущая платформа в архитектуре по умолчанию;
// --all — все платформы и все архитектуры; --only и --arch сужают; формат пакета
// добавляет свою платформу.
func makePlan(o Options, host string) Plan {
	var p Plan
	platforms := []string{host, Android}
	explicitPlat := map[string]bool{}
	switch {
	case o.FDroid:
		platforms = []string{Android}
		explicitPlat[Android] = true
	case len(o.Only) > 0:
		platforms = o.Only
		for _, x := range o.Only {
			explicitPlat[x] = true
		}
	case o.All:
		platforms = allPlatforms
	}
	formats := append([]string(nil), o.Formats...)
	if o.PackageAll {
		formats = allFormats
	}
	// Формат, для которого нет платформы, добавляет её (если --only не ограничил).
	if len(o.Only) == 0 && !o.FDroid {
		for _, f := range formats {
			if fp := formatPlatform[f]; fp != "" && !has(platforms, fp) && !o.PackageAll {
				platforms = append(platforms, fp)
				explicitPlat[fp] = true
			}
		}
	}
	// порядок: linux, windows, macos, android
	var ordered []string
	for _, x := range allPlatforms {
		if has(platforms, x) {
			ordered = append(ordered, x)
		}
	}
	for _, plat := range ordered {
		var archs []string
		switch {
		case plat == Android:
			archs = []string{"all"}
		case has(o.Archs, "all") || o.All && len(o.Archs) == 0:
			archs = platformArchs[plat]
		case len(o.Archs) > 0:
			for _, a := range o.Archs {
				if has(platformArchs[plat], a) {
					archs = append(archs, a)
				} else {
					p.Notes = append(p.Notes, fmt.Sprintf("%s: архитектуры %s нет — пропущено", plat, a))
				}
			}
		default:
			archs = []string{defaultArch[plat]}
		}
		for _, a := range archs {
			// В режиме --all то, что эта машина собрать не может, пропускается без ошибки.
			ex := !o.All || explicitPlat[plat]
			p.Targets = append(p.Targets, Target{OS: plat, Arch: a, Explicit: ex})
		}
	}
	for _, t := range p.Targets {
		for _, f := range formats {
			fp := formatPlatform[f]
			if fp == t.OS || f == "zip" && (t.OS == Windows || t.OS == MacOS) {
				p.Pkgs = append(p.Pkgs, Pkg{Format: f, T: t})
			}
		}
	}
	return p
}
