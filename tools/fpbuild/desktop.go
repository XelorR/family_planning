package main

import (
	"archive/tar"
	"compress/gzip"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// ================================================================ Linux

// Папка сборки Linux: build/linux-<arch>/FamilyPlanner — то же содержимое, что в .tar.gz.
func (b *Build) linuxStage(t Target) string {
	return filepath.Join(b.BuildDir, "linux-"+t.Arch, "FamilyPlanner")
}

func (b *Build) buildLinux(t Target) (string, error) {
	stage := b.linuxStage(t)
	os.RemoveAll(filepath.Dir(stage))
	os.MkdirAll(stage, 0o755)
	b.cleanSyso()
	if nativeLinux(t) {
		if err := b.linuxNative(t, stage); err != nil {
			return "", err
		}
	} else {
		eng := b.containerFor(t)
		if eng == "" {
			return "", skip("Linux %s собирается на Linux %s или в контейнере: установите podman или docker", t.Arch, t.Arch)
		}
		if err := b.linuxContainer(t, stage, eng); err != nil {
			return "", err
		}
	}
	if err := b.linuxFiles(stage); err != nil {
		return "", err
	}
	b.out[t.String()] = stage
	os.MkdirAll(b.Dist, 0o755)
	out := filepath.Join(b.Dist, b.distName(t, ".tar.gz"))
	if err := tarGz(filepath.Dir(stage), "FamilyPlanner", out); err != nil {
		return "", err
	}
	return out, nil
}

func (b *Build) linuxNative(t Target, stage string) error {
	logf("go build (Linux %s: Wayland + X11; Vulkan, при его отсутствии — OpenGL ES)", t.Arch)
	blog := filepath.Join(filepath.Dir(stage), "go-build.log")
	lf, _ := os.Create(blog)
	// app.ID — Wayland app_id: по нему окружение находит .desktop и значок окна
	err := run(cmdOpt{dir: b.Root, env: []string{"CGO_ENABLED=1"}, out: lf}, "go", "build", "-trimpath",
		"-ldflags", b.ldflags()+" -X gioui.org/app.ID="+appID, "-o", filepath.Join(stage, binName), "./cmd/familyplanner")
	lf.Close()
	if err == nil {
		return nil
	}
	logb, _ := os.ReadFile(blog)
	stepOut.Write(logb)
	// pkg-config/pkgconf: «Package 'x' … not found», «Package x was not found», «No package 'x' found»
	re := regexp.MustCompile(`(?:No package '([^']+)' found|Package '([^']+)'[^\n]*not found|Package ([A-Za-z0-9_.+-]+) was not found)`)
	mods := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(string(logb), -1) {
		for _, g := range m[1:] {
			if g != "" {
				mods[g] = true
			}
		}
	}
	if len(mods) > 0 {
		var list, hint []string
		pm := detectPM()
		for m := range mods {
			list = append(list, m)
			switch pm {
			case "dnf", "zypper":
				hint = append(hint, "pkgconfig("+m+")")
			case "apt":
				hint = append(hint, "lib"+m+"-dev")
			default:
				hint = append(hint, m)
			}
		}
		sort.Strings(list)
		return fail("сборке Gio не хватает модулей pkg-config: %s. Установите: %s", strings.Join(list, " "), installCmd(pm, hint))
	}
	return fail("go build для Linux не удался (см. %s)", rel(b.Root, blog))
}

func rel(root, p string) string {
	if r, err := filepath.Rel(root, p); err == nil {
		return filepath.ToSlash(r)
	}
	return p
}

// linuxContainer — сборка в Debian с кросс-компилятором (multiarch): без эмуляции,
// поэтому быстро и одинаково на Linux, macOS и Windows (Docker Desktop / Podman).
func (b *Build) linuxContainer(t Target, stage, eng string) error {
	img, err := b.containerImage(eng)
	if err != nil {
		return err
	}
	// Go внутри контейнера — linux той же архитектуры, что и движок контейнеров.
	carch := runtime.GOARCH
	name := "go-linux-" + carch
	e, err := b.lock.must(name)
	if err != nil {
		return err
	}
	goDir := filepath.Join(b.Tools, "go-"+e.Version+"-linux-"+carch)
	if !exists(filepath.Join(goDir, ".fp-ok")) {
		f, err := b.fetch(name)
		if err != nil {
			return err
		}
		os.RemoveAll(goDir)
		if err := extract(f, goDir, 1); err != nil {
			return err
		}
		os.WriteFile(filepath.Join(goDir, ".fp-ok"), nil, 0o644)
	}
	// модули качаются здесь (с проверкой по go.sum), контейнер работает без сети для Go
	if err := run(cmdOpt{dir: b.Root}, "go", "mod", "download"); err != nil {
		return fail("go mod download не удался")
	}
	rGo, _ := filepath.Rel(b.Root, goDir)
	rStage, _ := filepath.Rel(b.Root, stage)
	uid, gid := "0", "0"
	if runtime.GOOS == "linux" {
		uid, gid = strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	}
	logf("%s: Linux %s в контейнере %s (Debian multiarch, кросс-компилятор)", eng, t.Arch, img)
	return run(cmdOpt{}, eng, "run", "--rm", "--platform", "linux/"+carch,
		"-v", b.Root+":/src", "-w", "/src",
		"-e", "FP_GOROOT=/src/"+filepath.ToSlash(rGo), "-e", "FP_OUT=/src/"+filepath.ToSlash(rStage)+"/"+binName,
		"-e", "FP_LDFLAGS="+b.ldflags()+" -X gioui.org/app.ID="+appID, "-e", "FP_UID="+uid, "-e", "FP_GID="+gid,
		img, "bash", "/src/packaging/linux/container-build.sh", t.Arch)
}

// linuxFiles — ярлык, значки, метаданные AppStream и установщик ярлыка.
func (b *Build) linuxFiles(stage string) error {
	if err := copyTree(filepath.Join(b.Root, "assets", "icon", "hicolor"), filepath.Join(stage, "icons")); err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		mode os.FileMode
	}{{"install-desktop.sh", 0o755}, {appID + ".desktop", 0o644}} {
		if err := copyFile(filepath.Join(b.Root, "packaging", "linux", f.name), filepath.Join(stage, f.name), f.mode); err != nil {
			return err
		}
	}
	if err := copyFile(filepath.Join(b.Root, "LICENSE"), filepath.Join(stage, "LICENSE"), 0o644); err != nil {
		return err
	}
	meta, err := b.metainfo()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stage, appID+".metainfo.xml"), meta, 0o644)
}

func (b *Build) metainfo() ([]byte, error) {
	m, err := os.ReadFile(filepath.Join(b.Root, "packaging", "linux", appID+".metainfo.xml"))
	if err != nil {
		return nil, err
	}
	return []byte(strings.ReplaceAll(string(m), "@VERSION@", b.Version)), nil
}

// tarGz — воспроизводимый архив: упорядоченные имена, фиксированное время, владелец root.
func tarGz(base, dir, out string) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	mt := sourceEpoch()
	err = filepath.WalkDir(filepath.Join(base, dir), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(base, p)
		h := &tar.Header{Name: filepath.ToSlash(name), ModTime: mt, Mode: int64(st.Mode().Perm()), Uname: "root", Gname: "root", Format: tar.FormatPAX}
		if d.IsDir() {
			h.Typeflag, h.Name, h.Mode = tar.TypeDir, h.Name+"/", 0o755
			return tw.WriteHeader(h)
		}
		h.Typeflag, h.Size = tar.TypeReg, st.Size()
		if h.Mode&0o111 != 0 {
			h.Mode = 0o755
		} else {
			h.Mode = 0o644
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = copyAll(tw, src)
		return err
	})
	for _, c := range []interface{ Close() error }{tw, gz, f} {
		if cerr := c.Close(); err == nil {
			err = cerr
		}
	}
	return err
}

// ================================================================ Windows

func (b *Build) buildWindows(t Target) (string, error) {
	if err := b.ensureGogio(); err != nil {
		return "", err
	}
	b.cleanSyso()
	defer b.cleanSyso()
	dir := filepath.Join(b.BuildDir, "windows-"+t.Arch)
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o755)
	logf("gogio (Windows %s: чистый Go без cgo, значок и манифест DPI встраиваются)", t.Arch)
	exePath := filepath.Join(dir, "FamilyPlanner.exe") // имя без точек: см. cleanSyso
	if err := run(cmdOpt{dir: b.Root}, b.gogio, "-target", "windows", "-arch", t.Arch, "-appid", appID,
		"-icon", filepath.Join(b.Root, "assets", "icon", "appicon.png"), "-ldflags", b.ldflags(),
		"-o", exePath, "./cmd/familyplanner"); err != nil {
		return "", fail("gogio для Windows не удался")
	}
	b.out[t.String()] = exePath
	os.MkdirAll(b.Dist, 0o755)
	out := filepath.Join(b.Dist, b.distName(t, ".exe"))
	return out, copyFile(exePath, out, 0o755)
}

// ================================================================ macOS

var macArch = map[string]string{"arm64": "arm64", "amd64": "x86_64"}

func (b *Build) buildMacOS(t Target) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", skip("macOS собирается только на Mac (нужны Xcode Command Line Tools)")
	}
	if _, err := output(cmdOpt{}, "xcode-select", "-p"); err != nil {
		return "", fail("нет Xcode Command Line Tools. Установите: xcode-select --install")
	}
	if err := b.ensureGogio(); err != nil {
		return "", err
	}
	b.cleanSyso()
	dir := filepath.Join(b.BuildDir, "macos-"+t.Arch)
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o755)
	app := filepath.Join(dir, "FamilyPlanner.app")
	a := macArch[t.Arch]
	// cgo под «чужую» архитектуру Mac: clang умеет обе, достаточно -arch.
	env := []string{"CGO_ENABLED=1", "CC=xcrun clang -arch " + a, "CGO_CFLAGS=-arch " + a, "CGO_LDFLAGS=-arch " + a, "MACOSX_DEPLOYMENT_TARGET=11.0"}
	logf("gogio (macOS %s → FamilyPlanner.app)", t.Arch)
	if err := run(cmdOpt{dir: b.Root, env: env}, b.gogio, "-target", "macos", "-arch", t.Arch, "-appid", appID,
		"-icon", filepath.Join(b.Root, "assets", "icon", "appicon.png"), "-ldflags", b.ldflags(),
		"-o", app, "./cmd/familyplanner"); err != nil {
		return "", fail("gogio для macOS не удался")
	}
	// Apple Silicon не запускает неподписанный код: минимум — подпись ad-hoc.
	id := os.Getenv("FP_MACOS_SIGN_IDENTITY")
	if id == "" {
		id = "-"
	}
	args := []string{"--force", "--deep", "--sign", id}
	if id != "-" {
		args = append(args, "--options", "runtime", "--timestamp")
	}
	if err := run(cmdOpt{}, "codesign", append(args, app)...); err != nil {
		return "", fail("codesign не удался")
	}
	b.out[t.String()] = app
	os.MkdirAll(b.Dist, 0o755)
	out := filepath.Join(b.Dist, b.distName(t, ".zip"))
	os.Remove(out)
	// ditto сохраняет атрибуты и подпись пакета .app
	if err := run(cmdOpt{}, "ditto", "-c", "-k", "--keepParent", app, out); err != nil {
		return "", err
	}
	return out, nil
}

// ================================================================ сервер синхронизации

// buildServer — fpsync-server: чистый Go без cgo, собирается на любой машине.
func (b *Build) buildServer(t Target) (string, error) {
	os.MkdirAll(b.Dist, 0o755)
	out := filepath.Join(b.Dist, "fpsync-server-"+b.Version+"-linux-"+archLabel[t.Arch])
	logf("go build fpsync-server (Linux %s, без cgo)", t.Arch)
	if err := run(cmdOpt{dir: b.Root, env: []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + t.Arch}}, "go", "build", "-trimpath",
		"-ldflags", b.ldflags(), "-o", out, "./cmd/fpsync-server"); err != nil {
		return "", fail("go build fpsync-server не удался")
	}
	return out, nil
}
