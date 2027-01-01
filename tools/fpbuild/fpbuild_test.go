package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func plan(t *testing.T, host string, args ...string) []string {
	t.Helper()
	o, err := parseArgs(args)
	if err != nil {
		t.Fatal(err)
	}
	p := makePlan(o, host)
	var out []string
	for _, x := range p.Targets {
		out = append(out, x.String())
	}
	for _, x := range p.Pkgs {
		out = append(out, x.String())
	}
	return out
}

func TestPlan(t *testing.T) {
	cases := []struct {
		host string
		args []string
		want string
	}{
		{Linux, nil, "linux-amd64 android"},
		{Windows, nil, "windows-amd64 android"},
		{MacOS, nil, "macos-arm64 android"},
		{Linux, []string{"--only", "linux"}, "linux-amd64"},
		{Linux, []string{"--only=android,windows"}, "windows-amd64 android"},
		{Linux, []string{"--arch", "arm"}, "linux-arm64 android"},
		{Linux, []string{"--arch", "ppc", "--only", "linux,windows"}, "linux-ppc64le"},
		{MacOS, []string{"--arch", "x86-64,arm"}, "macos-amd64 macos-arm64 android"},
		{Linux, []string{"--all"}, "linux-amd64 linux-arm64 linux-ppc64le windows-amd64 windows-arm64 macos-arm64 macos-amd64 android server-amd64 server-arm64"},
		{Linux, []string{"--only", "server"}, "server-amd64"},
		{Linux, []string{"--package", "deb,rpm"}, "linux-amd64 android deb:linux-amd64 rpm:linux-amd64"},
		{Linux, []string{"--package", "winget"}, "linux-amd64 windows-amd64 android winget:windows-amd64"},
		{Linux, []string{"--play"}, "linux-amd64 android aab:android"},
		{Windows, []string{"--package-all"}, "windows-amd64 android zip:windows-amd64 winget:windows-amd64 scoop:windows-amd64 aab:android"},
		{Linux, []string{"--fdroid"}, "android"},
		{Linux, []string{"--only", "linux", "--arch", "all", "--package", "arch"}, "linux-amd64 linux-arm64 linux-ppc64le arch:linux-amd64 arch:linux-arm64 arch:linux-ppc64le"},
	}
	for _, c := range cases {
		got := strings.Join(plan(t, c.host, c.args...), " ")
		if got != c.want {
			t.Errorf("%s %v:\n got  %s\n want %s", c.host, c.args, got, c.want)
		}
	}
}

func TestExplicit(t *testing.T) {
	o, _ := parseArgs([]string{"--all"})
	for _, x := range makePlan(o, Linux).Targets {
		if x.Explicit {
			t.Errorf("--all: %s не должен быть обязательным", x)
		}
	}
	o, _ = parseArgs(nil)
	for _, x := range makePlan(o, Linux).Targets {
		if !x.Explicit {
			t.Errorf("по умолчанию %s обязателен", x)
		}
	}
}

func TestArgErrors(t *testing.T) {
	for _, a := range [][]string{{"--arch", "mips"}, {"--only", "beos"}, {"--package", "msi"}, {"--fdroid", "--all"}, {"--arch"}, {"--bogus"}} {
		if _, err := parseArgs(a); err == nil {
			t.Errorf("%v: ожидалась ошибка", a)
		}
	}
}

func TestVersionCode(t *testing.T) {
	for v, want := range map[string]int{"0.1.1": 101, "0.2.0": 200, "1.4.12": 10412, "2": 20000} {
		if got := versionCode(v); got != want {
			t.Errorf("%s → %d, want %d", v, got, want)
		}
	}
}

func sampleTree() []pfile {
	return []pfile{
		{"usr/bin/family-planner", 0o755, []byte("#!/bin/sh\necho hi\n")},
		{"usr/share/applications/app.familyplanner.desktop", 0o644, []byte("[Desktop Entry]\nName=Family Planner\n")},
		{"usr/share/icons/hicolor/48x48/apps/app.familyplanner.png", 0o644, bytes.Repeat([]byte{1, 2, 3}, 1000)},
	}
}

func need(t *testing.T, tool string) {
	if _, err := exec.LookPath(tool); err != nil {
		t.Skip("нет " + tool)
	}
}

func sh(t *testing.T, dir, script string) string {
	t.Helper()
	c := exec.Command("bash", "-c", script)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return string(out)
}

func TestDeb(t *testing.T) {
	need(t, "bsdtar")
	d := t.TempDir()
	data, err := buildDeb(debMeta{Version: "0.2.0", Arch: "amd64", Maintainer: "X <x@y>", Depends: []string{"libc6 (>= 2.34)", "libegl1"}, Recommends: []string{"zenity | kdialog"}}, sampleTree(), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, "p.deb"), data, 0o644)
	// ar: debian-binary должен быть первым и равен «2.0»
	out := sh(t, d, "mkdir x && cd x && ar x ../p.deb && ls && cat debian-binary && tar -xzOf control.tar.gz ./control && tar -tzvf data.tar.gz")
	for _, want := range []string{"control.tar.gz", "data.tar.gz", "2.0", "Package: family-planner", "Depends: libc6 (>= 2.34), libegl1", "Installed-Size: 3",
		"-rwxr-xr-x root/root", "./usr/bin/family-planner", "./usr/share/icons/hicolor/48x48/apps/"} {
		if !strings.Contains(out, want) {
			t.Errorf("в .deb нет %q:\n%s", want, out)
		}
	}
	if fs := strings.Fields(sh(t, d, "ar t p.deb")); strings.Join(fs, " ") != "debian-binary control.tar.gz data.tar.gz" {
		t.Errorf("порядок членов ar: %v", fs)
	}
	if _, err := exec.LookPath("dpkg-deb"); err == nil {
		sh(t, d, "dpkg-deb -I p.deb && dpkg-deb -c p.deb")
	}
}

func TestArchPkg(t *testing.T) {
	need(t, "bsdtar")
	d := t.TempDir()
	data, err := buildArchPkg("0.2.0", "x86_64", []string{"glibc", "wayland"}, sampleTree(), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, "p.pkg.tar.gz"), data, 0o644)
	list := sh(t, d, "bsdtar -tf p.pkg.tar.gz")
	if !strings.HasPrefix(list, ".PKGINFO\n") || !strings.Contains(list, "usr/bin/family-planner") || strings.Contains(list, "./") {
		t.Errorf("содержимое:\n%s", list)
	}
	info := sh(t, d, "bsdtar -xOf p.pkg.tar.gz .PKGINFO")
	for _, want := range []string{"pkgname = family-planner", "pkgver = 0.2.0-1", "arch = x86_64", "depend = glibc", "depend = wayland"} {
		if !strings.Contains(info, want) {
			t.Errorf(".PKGINFO без %q:\n%s", want, info)
		}
	}
}

func TestRPM(t *testing.T) {
	need(t, "rpm")
	d := t.TempDir()
	data, err := buildRPM(rpmMeta{Version: "0.2.0", Release: "1", Arch: "x86_64", Requires: []string{"libc.so.6()(64bit)", "libc.so.6(GLIBC_2.34)(64bit)"}}, sampleTree(), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, "p.rpm")
	os.WriteFile(p, data, 0o644)
	info := sh(t, d, "rpm -qpi --nosignature p.rpm; rpm -qpl --nosignature p.rpm; rpm -qpR --nosignature p.rpm; rpm -qp --nosignature --provides p.rpm; rpm -qp --nosignature --dump p.rpm")
	for _, want := range []string{"Name        : family-planner", "Version     : 0.2.0", "Architecture: x86_64", "/usr/bin/family-planner",
		"/usr/share/icons/hicolor/48x48/apps/app.familyplanner.png", "libc.so.6(GLIBC_2.34)(64bit)", "rpmlib(FileDigests) <= 4.6.0-1",
		"family-planner = 0.2.0-1", "family-planner(x86-64) = 0.2.0-1", "0100755 root root"} {
		if !strings.Contains(info, want) {
			t.Errorf("rpm: нет %q:\n%s", want, info)
		}
	}
	k := sh(t, d, "rpm -Kv --nosignature p.rpm")
	if strings.Contains(k, "BAD") || !strings.Contains(k, "SHA256 digest: OK") {
		t.Errorf("rpm -K:\n%s", k)
	}
	if _, err := exec.LookPath("rpm2cpio"); err == nil {
		if out := sh(t, d, "rpm2cpio p.rpm | bsdtar -xOf - ./usr/bin/family-planner"); out != "#!/bin/sh\necho hi\n" {
			t.Errorf("payload: %q", out)
		}
	}
}

func TestELFDeps(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip()
	}
	d, err := readELFDeps("/bin/ls")
	if err != nil {
		t.Skip(err)
	}
	if !has(d.libs, "libc.so.6") || d.glibc == "" || !verLess("2.0", d.glibc) {
		t.Errorf("ls: %+v", d)
	}
	if !verLess("2.9", "2.34") || verLess("2.34", "2.34") || !verLess("", "2.1") {
		t.Error("verLess")
	}
}

func TestExtractAARAndTarGz(t *testing.T) {
	d := t.TempDir()
	aar := filepath.Join(d, "lib.aar")
	f, err := os.Create(aar)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("jni/arm64-v8a/libgio.so")
	w.Write([]byte("so"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := extract(aar, filepath.Join(d, "aar-out"), 0); err != nil {
		t.Fatalf("extract .aar: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(d, "aar-out", "jni", "arm64-v8a", "libgio.so")); err != nil || string(b) != "so" {
		t.Fatalf("extract .aar: %q, %v", b, err)
	}

	tgz := filepath.Join(d, "tool.tar.gz")
	f, err = os.Create(tgz)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "top/bin/x", Mode: 0o755, Size: 1})
	tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	f.Close()
	if err := extract(tgz, filepath.Join(d, "tar-out"), 1); err != nil {
		t.Fatalf("extract .tar.gz: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(d, "tar-out", "bin", "x")); err != nil || string(b) != "x" {
		t.Fatalf("extract .tar.gz: %q, %v", b, err)
	}
}

func TestLock(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "tools.lock")
	os.WriteFile(p, []byte("# c|x|y|z\ngo-linux-amd64|1.27.5|https://x/go.tar.gz|\njdk|17|u|abc\n"), 0o644)
	l, err := readLock(p)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := l.get("jdk"); !ok || e.SHA != "abc" {
		t.Fatal(e)
	}
	if err := l.set("go-linux-amd64", 3, "ff"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "go-linux-amd64|1.27.5|https://x/go.tar.gz|ff\n") || !strings.HasPrefix(string(b), "# c|x|y|z\n") {
		t.Errorf("%s", b)
	}
}
