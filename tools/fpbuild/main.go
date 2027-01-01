// fpbuild — сборка «Семейного планировщика». Запускается из build.sh / build.cmd,
// которые сначала ставят закреплённую версию Go в .tools/.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const usage = `Семейный планировщик — сборка.

  ./build.sh [параметры]          (Linux, macOS)
  build.cmd  [параметры]          (Windows)

Без параметров: тесты ядра + Android + текущая платформа
(Linux и Windows — x86-64, macOS — Apple Silicon).

  --only linux,windows,macos,android,server
                                       только эти платформы (server — сервер синхронизации
                                       fpsync-server для Linux; собирается с --all или явно)
  --arch x86-64,arm,ppc | all          архитектуры (ppc — только Linux ppc64le)
  --all                                все платформы и все архитектуры; то, что эта
                                       машина собрать не может, пропускается
  --package deb,rpm,arch,flatpak,zip,winget,scoop,dmg,aab
                                       упаковать; формат добавляет свою платформу
  --package-all                        все форматы для собранных платформ
  --play                               то же, что --package aab (Google Play)
  --fdroid                             Android для F-Droid: неподписанный APK, SDK и NDK
                                       из окружения (ANDROID_HOME, ANDROID_NDK_HOME)
  --no-tests                           не запускать тесты ядра
  --pin                                закрепить версии и sha256 в tools.lock, go.mod, go.sum
  --accept-android-licenses            согласие с лицензиями Android SDK без вопроса
  --install-system-deps                ставить системные пакеты Linux без вопроса
  --dry-run                            только показать план

Результаты — в dist/, журналы — в build/logs/.
Переменные: FP_SIGNING_DIR (ключи подписи), FP_RELEASE_URL (адрес выкладки для
winget/scoop), FP_MACOS_SIGN_IDENTITY, FP_ANDROID_ABIS, FP_CONTAINER (podman|docker).
`

const (
	appID    = "app.familyplanner"
	appName  = "Family Planner"
	binName  = "family-planner"
	homepage = "https://github.com/familyplanner/family-planner" // поменяйте на свой репозиторий
)

// Build — состояние одного запуска.
type Build struct {
	O                                    Options
	Root, Tools, BuildDir, Dist, LogDir  string
	Version                              string
	lock                                 *lockFile
	plan                                 Plan
	host                                 string
	out                                  map[string]string // сборка → путь к результату (stage, .exe, .app)
	depsFail                             map[string]string
	goEnv                                []string
	gogio, javaHome, sdk, btDir, ndkRoot string
}

type step struct {
	name string
	t    *Target
	pkg  *Pkg
	fn   func() (string, error)
}

type result struct {
	status, detail string
}

func main() {
	o, err := parseArgs(os.Args[1:])
	if err != nil || o.Help {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		fmt.Fprint(os.Stderr, usage)
		if err != nil {
			os.Exit(2)
		}
		return
	}
	root, err := findRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	b := &Build{O: o, Root: root, Tools: filepath.Join(root, ".tools"), BuildDir: filepath.Join(root, "build"),
		Dist: filepath.Join(root, "dist"), out: map[string]string{}, depsFail: map[string]string{}, host: hostPlatform()}
	b.LogDir = filepath.Join(b.BuildDir, "logs")
	v, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	b.Version = strings.TrimSpace(string(v))
	if b.lock, err = readLock(filepath.Join(root, "tools.lock")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	b.plan = makePlan(o, b.host)
	os.Exit(b.runAll())
}

func findRoot() (string, error) {
	if r := os.Getenv("FP_ROOT"); r != "" {
		return filepath.Abs(r)
	}
	d, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(d, "tools.lock")); err == nil {
			return d, nil
		}
		p := filepath.Dir(d)
		if p == d {
			return "", errors.New("не найден корень проекта (tools.lock)")
		}
		d = p
	}
}

func (b *Build) steps() []step {
	var s []step
	if b.O.Pin {
		s = append(s, step{name: "pin", fn: b.stepPin})
	}
	if b.O.Tests {
		s = append(s, step{name: "tests", fn: b.stepTests})
	}
	for i := range b.plan.Targets {
		t := &b.plan.Targets[i]
		s = append(s, step{name: t.String(), t: t, fn: func() (string, error) { return b.buildTarget(*t) }})
	}
	for i := range b.plan.Pkgs {
		p := &b.plan.Pkgs[i]
		s = append(s, step{name: p.String(), pkg: p, fn: func() (string, error) { return b.buildPkg(*p) }})
	}
	return s
}

func (b *Build) runAll() int {
	steps := b.steps()
	fmt.Fprintf(os.Stderr, "%s %s %s на %s/%s\n", paint("1", "==>"), appName, b.Version, runtime.GOOS, runtime.GOARCH)
	for _, n := range b.plan.Notes {
		warnf("%s", n)
	}
	if b.O.DryRun {
		for _, s := range steps {
			extra := ""
			if s.t != nil && !s.t.Explicit {
				extra = " (если возможно на этой машине)"
			}
			fmt.Println(s.name + extra)
		}
		return 0
	}
	os.MkdirAll(b.LogDir, 0o755)
	b.checkSystemDeps()

	res := map[string]result{}
	var order []string
	stop := ""
	for _, s := range steps {
		order = append(order, s.name)
		if stop != "" {
			res[s.name] = result{"fail", "пропущено: не прошёл шаг «" + stop + "»"}
			continue
		}
		if s.pkg != nil {
			if r := res[s.pkg.T.String()]; r.status != "ok" {
				st := "skip"
				if r.status == "fail" {
					st = "fail"
				}
				res[s.name] = result{st, "нет сборки " + s.pkg.T.String()}
				continue
			}
		}
		fmt.Fprintf(os.Stderr, "%s %s\n", paint("1", "==>"), paint("1", "Шаг: "+s.name))
		lf, _ := os.Create(filepath.Join(b.LogDir, strings.ReplaceAll(s.name, ":", "_")+".log"))
		stepOut = io.MultiWriter(os.Stderr, lf)
		art, err := s.fn()
		stepOut = os.Stderr
		lf.Close()
		var se skipError
		switch {
		case err == nil:
			if rel, e := filepath.Rel(b.Root, art); e == nil && !strings.HasPrefix(rel, "..") {
				art = filepath.ToSlash(rel)
			}
			res[s.name] = result{"ok", art}
		case errors.As(err, &se) && (s.t == nil || !s.t.Explicit) && (s.pkg == nil || !s.pkg.T.Explicit):
			res[s.name] = result{"skip", se.msg}
		default:
			res[s.name] = result{"fail", err.Error()}
			if s.name == "pin" || s.name == "tests" {
				stop = s.name
			}
		}
	}

	fmt.Println()
	w := 10
	for _, n := range order {
		if len([]rune(n)) > w {
			w = len([]rune(n))
		}
	}
	fmt.Println(paint("1", fmt.Sprintf("%-*s  %-7s %s", w, "Шаг", "Статус", "Результат")))
	failed := false
	for _, n := range order {
		r := res[n]
		st := map[string]string{"ok": paint("32", "OK     "), "skip": paint("33", "ПРОПУСК"), "fail": paint("31", "ОШИБКА ")}[r.status]
		fmt.Printf("%-*s  %s %s\n", w, n, st, r.detail)
		if r.status == "fail" {
			failed = true
		}
	}
	if failed {
		fmt.Println("Полные журналы: build/logs/")
		return 1
	}
	return 0
}

// ---------------------------------------------------------------- шаги

func (b *Build) stepPin() (string, error) {
	logf("Закрепляю версии Go-модулей (целостность проверяется по sum.golang.org)")
	if err := run(cmdOpt{dir: b.Root}, "go", "get", "gioui.org@latest"); err != nil {
		return "", err
	}
	if err := run(cmdOpt{dir: b.Root}, "go", "mod", "tidy"); err != nil {
		return "", err
	}
	gv, err := output(cmdOpt{dir: b.Root}, "go", "list", "-m", "-f", "{{.Version}}", "gioui.org/cmd@latest")
	if err != nil {
		return "", fail("не удалось узнать версию gioui.org/cmd")
	}
	if err := b.lock.set("gogio", 1, gv); err != nil {
		return "", err
	}
	// Go и JDK всех платформ закрепляются по официальным спискам — без скачивания.
	var names []string
	for _, ln := range b.lock.lines {
		f := strings.Split(ln, "|")
		if len(f) >= 4 && f[3] == "" && (strings.HasPrefix(f[0], "go-") || strings.HasPrefix(f[0], "jdk-")) {
			names = append(names, f[0])
		}
	}
	sort.Strings(names)
	for _, n := range names {
		e, _ := b.lock.get(n)
		sha, err := officialSHA(n, e.URL)
		if err != nil {
			warnf("%s: официальный sha256 не получен (%v) — закрепится при первом скачивании с --pin", n, err)
			continue
		}
		b.lock.set(n, 3, sha)
		logf("Закреплено: %s %s", n, sha)
	}
	// Остальное (Android SDK, bundletool, образ контейнера) закрепляется при первом скачивании с --pin.
	return "tools.lock, go.mod, go.sum", nil
}

func (b *Build) stepTests() (string, error) {
	logf("go test ./internal/... (ядро: модель, сетка, жесты, хранение, печать, синхронизация, переводы)")
	if err := run(cmdOpt{dir: b.Root}, "go", "test", "-count=1", "./internal/..."); err != nil {
		return "", fail("тесты ядра не прошли — сборка остановлена")
	}
	return "ядро: все тесты прошли", nil
}

func (b *Build) buildTarget(t Target) (string, error) {
	if msg := b.depsFail[t.String()]; msg != "" {
		return "", fail("%s", msg)
	}
	switch t.OS {
	case Linux:
		return b.buildLinux(t)
	case Windows:
		return b.buildWindows(t)
	case MacOS:
		return b.buildMacOS(t)
	case Server:
		return b.buildServer(t)
	case Android:
		if b.O.FDroid {
			return b.buildAndroid(flavorFDroid)
		}
		return b.buildAndroid(flavorFull)
	}
	return "", fail("неизвестная платформа %s", t.OS)
}

func (b *Build) buildPkg(p Pkg) (string, error) {
	switch p.Format {
	case "deb":
		return b.pkgDeb(p.T)
	case "rpm":
		return b.pkgRPM(p.T)
	case "arch":
		return b.pkgArch(p.T)
	case "flatpak":
		return b.pkgFlatpak(p.T)
	case "zip":
		if p.T.OS == MacOS {
			return b.pkgMacZip(p.T)
		}
		return b.pkgWinZip(p.T)
	case "winget":
		return b.pkgWinget(p.T)
	case "scoop":
		return b.pkgScoop(p.T)
	case "dmg":
		return b.pkgDMG(p.T)
	case "aab":
		return b.buildAndroid(flavorPlay)
	}
	return "", fail("неизвестный формат %s", p.Format)
}

// distName — имя файла результата: FamilyPlanner-0.2.0-linux-x64.tar.gz.
func (b *Build) distName(t Target, ext string) string {
	n := "FamilyPlanner-" + b.Version
	if t.OS != Android {
		n += "-" + t.OS
		if l := archLabel[t.Arch]; l != "" {
			n += "-" + l
		}
	}
	return n + ext
}

func (b *Build) ldflags() string { return "-s -w -buildid= -X main.version=" + b.Version }
