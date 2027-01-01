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

// Linux build folder: build/linux-<arch>/FamilyPlanner, the same content as the .tar.gz.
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
			return "", skip("Linux %s is built on Linux %s or in a container: install podman or docker", t.Arch, t.Arch)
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
	logf("go build (Linux %s: Wayland + X11; Vulkan, falling back to OpenGL ES)", t.Arch)
	blog := filepath.Join(filepath.Dir(stage), "go-build.log")
	lf, _ := os.Create(blog)
	// app.ID is the Wayland app_id: the desktop uses it to find the .desktop file and the window icon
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
		return fail("the Gio build is missing pkg-config modules: %s. Install: %s", strings.Join(list, " "), installCmd(pm, hint))
	}
	return fail("go build for Linux failed (see %s)", rel(b.Root, blog))
}

func rel(root, p string) string {
	if r, err := filepath.Rel(root, p); err == nil {
		return filepath.ToSlash(r)
	}
	return p
}

// linuxContainer builds in Debian with a cross compiler (multiarch): no emulation,
// so it is fast and identical on Linux, macOS and Windows (Docker Desktop / Podman).
func (b *Build) linuxContainer(t Target, stage, eng string) error {
	img, err := b.containerImage(eng)
	if err != nil {
		return err
	}
	// Go inside the container is linux of the same architecture as the container engine.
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
	// modules are downloaded here (verified against go.sum); in the container Go runs without network
	if err := run(cmdOpt{dir: b.Root}, "go", "mod", "download"); err != nil {
		return fail("go mod download failed")
	}
	rGo, _ := filepath.Rel(b.Root, goDir)
	rStage, _ := filepath.Rel(b.Root, stage)
	uid, gid := "0", "0"
	if runtime.GOOS == "linux" {
		uid, gid = strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	}
	logf("%s: Linux %s in container %s (Debian multiarch, cross compiler)", eng, t.Arch, img)
	return run(cmdOpt{}, eng, "run", "--rm", "--platform", "linux/"+carch,
		"-v", b.Root+":/src", "-w", "/src",
		"-e", "FP_GOROOT=/src/"+filepath.ToSlash(rGo), "-e", "FP_OUT=/src/"+filepath.ToSlash(rStage)+"/"+binName,
		"-e", "FP_LDFLAGS="+b.ldflags()+" -X gioui.org/app.ID="+appID, "-e", "FP_UID="+uid, "-e", "FP_GID="+gid,
		img, "bash", "/src/packaging/linux/container-build.sh", t.Arch)
}

// linuxFiles: the launcher, icons, AppStream metadata and the launcher installer.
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

// tarGz is a reproducible archive: sorted names, fixed time, root owner.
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
	logf("gogio (Windows %s: pure Go without cgo; the icon and DPI manifest are embedded)", t.Arch)
	exePath := filepath.Join(dir, "FamilyPlanner.exe") // a name without dots: see cleanSyso
	if err := run(cmdOpt{dir: b.Root}, b.gogio, "-target", "windows", "-arch", t.Arch, "-appid", appID,
		"-icon", filepath.Join(b.Root, "assets", "icon", "appicon.png"), "-ldflags", b.ldflags(),
		"-o", exePath, "./cmd/familyplanner"); err != nil {
		return "", fail("gogio for Windows failed")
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
		return "", skip("macOS is built only on a Mac (Xcode Command Line Tools are required)")
	}
	if _, err := output(cmdOpt{}, "xcode-select", "-p"); err != nil {
		return "", fail("Xcode Command Line Tools are missing. Install: xcode-select --install")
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
	// cgo for the "other" Mac architecture: clang handles both, -arch is enough.
	env := []string{"CGO_ENABLED=1", "CC=xcrun clang -arch " + a, "CGO_CFLAGS=-arch " + a, "CGO_LDFLAGS=-arch " + a, "MACOSX_DEPLOYMENT_TARGET=11.0"}
	logf("gogio (macOS %s → FamilyPlanner.app)", t.Arch)
	if err := run(cmdOpt{dir: b.Root, env: env}, b.gogio, "-target", "macos", "-arch", t.Arch, "-appid", appID,
		"-icon", filepath.Join(b.Root, "assets", "icon", "appicon.png"), "-ldflags", b.ldflags(),
		"-o", app, "./cmd/familyplanner"); err != nil {
		return "", fail("gogio for macOS failed")
	}
	// Apple Silicon does not run unsigned code: at minimum an ad-hoc signature.
	id := os.Getenv("FP_MACOS_SIGN_IDENTITY")
	if id == "" {
		id = "-"
	}
	args := []string{"--force", "--deep", "--sign", id}
	if id != "-" {
		args = append(args, "--options", "runtime", "--timestamp")
	}
	if err := run(cmdOpt{}, "codesign", append(args, app)...); err != nil {
		return "", fail("codesign failed")
	}
	b.out[t.String()] = app
	os.MkdirAll(b.Dist, 0o755)
	out := filepath.Join(b.Dist, b.distName(t, ".zip"))
	os.Remove(out)
	// ditto preserves attributes and the .app bundle signature
	if err := run(cmdOpt{}, "ditto", "-c", "-k", "--keepParent", app, out); err != nil {
		return "", err
	}
	return out, nil
}

// ================================================================ sync server

// buildServer builds fpsync-server: pure Go without cgo, it builds on any machine.
func (b *Build) buildServer(t Target) (string, error) {
	os.MkdirAll(b.Dist, 0o755)
	out := filepath.Join(b.Dist, "fpsync-server-"+b.Version+"-linux-"+archLabel[t.Arch])
	logf("go build fpsync-server (Linux %s, no cgo)", t.Arch)
	if err := run(cmdOpt{dir: b.Root, env: []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + t.Arch}}, "go", "build", "-trimpath",
		"-ldflags", b.ldflags(), "-o", out, "./cmd/fpsync-server"); err != nil {
		return "", fail("go build fpsync-server failed")
	}
	return out, nil
}
