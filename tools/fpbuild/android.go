package main

import (
	"archive/zip"
	"bytes"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type flavor int

const (
	flavorFull   flavor = iota // APK for manual install: access to the shared Syncthing folder, signed with a local key
	flavorFDroid               // the same, unsigned: F-Droid signs it itself
	flavorPlay                 // AAB for Google Play: no "All files access", signed with the upload key
)

const androidMinSDK = 26

func (f flavor) name() string { return [...]string{"full", "fdroid", "play"}[f] }

// versionCode: 0.2.0 → 200, 1.4.12 → 10412. It grows with every version, as both Play and F-Droid require.
func versionCode(v string) int {
	p := strings.SplitN(v, ".", 3)
	n := 0
	for i, m := range []int{10000, 100, 1} {
		if i < len(p) {
			x, _ := strconv.Atoi(strings.TrimLeft(p[i], "v"))
			n += x * m
		}
	}
	return n
}

func (b *Build) buildAndroid(fl flavor) (string, error) {
	if err := b.ensureAndroidSDK(); err != nil {
		return "", err
	}
	if err := b.ensureJDK(); err != nil {
		return "", err
	}
	if err := b.ensureGogio(); err != nil {
		return "", err
	}
	b.cleanSyso()
	plat, _ := b.lock.must("android-platform")
	target, _ := strconv.Atoi(strings.TrimPrefix(plat.Version, "android-"))
	ajar := filepath.Join(b.sdk, "platforms", plat.Version, "android.jar")
	bt := func(tool string) string { return filepath.Join(b.btDir, tool) }
	out := filepath.Join(b.BuildDir, "android-"+fl.name())
	os.RemoveAll(out)
	for _, d := range []string{"gen", "classes", "dex", "aar"} {
		os.MkdirAll(filepath.Join(out, d), 0o755)
	}
	env := b.androidEnv()
	abis := os.Getenv("FP_ANDROID_ABIS")
	if abis == "" {
		abis = "arm64,arm,amd64"
	}
	tags := ""
	manifest := filepath.Join(b.Root, "android", "AndroidManifest.xml")
	if fl == flavorPlay {
		tags = "play"
		manifest = filepath.Join(b.Root, "android", "AndroidManifest.play.xml")
	}

	logf("gogio: Go code and the Gio Java part → .aar (%s, flavor %s)", abis, fl.name())
	// max-page-size=16384: 16 KB pages (a Google Play requirement for new devices)
	args := []string{"-target", "android", "-buildmode", "archive", "-arch", abis, "-minsdk", strconv.Itoa(androidMinSDK),
		"-appid", appID, "-ldflags", b.ldflags() + " -extldflags=-Wl,-z,max-page-size=16384", "-o", filepath.Join(out, "gio.aar")}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	if err := run(cmdOpt{dir: b.Root, env: env}, b.gogio, append(args, "./cmd/familyplanner")...); err != nil {
		return "", fail("gogio for Android failed")
	}
	aar := filepath.Join(out, "aar")
	if err := extract(filepath.Join(out, "gio.aar"), aar, 0); err != nil {
		return "", err
	}
	if !exists(filepath.Join(aar, "classes.jar")) {
		return "", fail("gio.aar has no classes.jar")
	}
	libs, _ := filepath.Glob(filepath.Join(aar, "jni", "*", "*.so"))
	sort.Strings(libs)
	if len(libs) == 0 {
		return "", fail("gio.aar has no native libraries jni/*/*.so")
	}
	vcode := strconv.Itoa(versionCode(b.Version))

	logf("aapt2: manifest and resources (targetSdk %d, versionCode %s)", target, vcode)
	if err := run(cmdOpt{env: env}, bt(exe("aapt2")), "compile", "--dir", filepath.Join(b.Root, "android", "res"), "-o", filepath.Join(out, "res.zip")); err != nil {
		return "", err
	}
	var extra []string
	if gr := filepath.Join(aar, "res"); exists(gr) && !emptyDir(gr) {
		if err := run(cmdOpt{env: env}, bt(exe("aapt2")), "compile", "--dir", gr, "-o", filepath.Join(out, "gio-res.zip")); err != nil {
			return "", err
		}
		extra = []string{"-R", filepath.Join(out, "gio-res.zip"), "--extra-packages", "org.gioui", "--auto-add-overlay"}
	}
	base := filepath.Join(out, "base.apk")
	link := []string{"link", "-o", base, "-I", ajar, "--manifest", manifest, "--java", filepath.Join(out, "gen"),
		"--min-sdk-version", strconv.Itoa(androidMinSDK), "--target-sdk-version", strconv.Itoa(target),
		"--version-code", vcode, "--version-name", b.Version}
	if fl == flavorPlay {
		link = append(link, "--proto-format") // an .aab needs resources in protobuf format
	}
	link = append(append(link, extra...), filepath.Join(out, "res.zip"))
	if err := run(cmdOpt{env: env}, bt(exe("aapt2")), link...); err != nil {
		return "", err
	}

	logf("javac + d8")
	var srcs []string
	for _, d := range []string{filepath.Join(b.Root, "android", "src"), filepath.Join(out, "gen")} {
		filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
			if err == nil && strings.HasSuffix(p, ".java") {
				srcs = append(srcs, p)
			}
			return nil
		})
	}
	os.WriteFile(filepath.Join(out, "sources.txt"), []byte(argFile(srcs)), 0o644)
	cp := ajar + string(os.PathListSeparator) + filepath.Join(aar, "classes.jar")
	if err := run(cmdOpt{env: env}, b.java("javac"), "-encoding", "UTF-8", "--release", "11", "-nowarn", "-Xlint:-options",
		"-classpath", cp, "-d", filepath.Join(out, "classes"), "@"+filepath.Join(out, "sources.txt")); err != nil {
		return "", err
	}
	var classes []string
	filepath.WalkDir(filepath.Join(out, "classes"), func(p string, e os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".class") {
			classes = append(classes, p)
		}
		return nil
	})
	// d8 does not understand quotes in an @-file, so paths are relative to out
	// (they contain no spaces even if the project path does).
	os.WriteFile(filepath.Join(out, "classes.txt"), []byte(argFileRel(classes, out)), 0o644)
	if err := run(cmdOpt{dir: out, env: env}, bt(bat("d8")), "--release", "--min-api", strconv.Itoa(androidMinSDK), "--lib", ajar,
		"--output", "dex", "@classes.txt", filepath.Join("aar", "classes.jar")); err != nil {
		return "", err
	}
	dex := filepath.Join(out, "dex", "classes.dex")
	add := []zipAdd{{dex, "classes.dex"}}
	for _, so := range libs {
		r, _ := filepath.Rel(filepath.Join(aar, "jni"), so)
		add = append(add, zipAdd{so, "lib/" + filepath.ToSlash(r)})
	}
	os.MkdirAll(b.Dist, 0o755)

	if fl == flavorPlay {
		return b.finishAAB(out, base, add, env)
	}

	logf("Packaging and alignment (16 KB pages)")
	unsigned := filepath.Join(out, "unsigned.apk")
	if err := apkAdd(base, unsigned, add); err != nil {
		return "", err
	}
	aligned := filepath.Join(out, "aligned.apk")
	if err := run(cmdOpt{env: env}, bt(exe("zipalign")), "-P", "16", "-f", "4", unsigned, aligned); err != nil {
		return "", err
	}
	if fl == flavorFDroid {
		dst := filepath.Join(b.Dist, "fdroid", "FamilyPlanner-"+b.Version+"-unsigned.apk")
		os.MkdirAll(filepath.Dir(dst), 0o755)
		return dst, copyFile(aligned, dst, 0o644)
	}
	ks, pass, err := b.ensureKey("release", "Family Planner")
	if err != nil {
		return "", err
	}
	apk := filepath.Join(b.Dist, "FamilyPlanner-"+b.Version+".apk")
	if err := run(cmdOpt{env: env}, bt(bat("apksigner")), "sign", "--ks", ks, "--ks-key-alias", "familyplanner",
		"--ks-pass", "file:"+pass, "--out", apk, aligned); err != nil {
		return "", err
	}
	if err := run(cmdOpt{env: env}, bt(bat("apksigner")), "verify", apk); err != nil {
		return "", err
	}
	os.Remove(apk + ".idsig")
	return apk, nil
}

func emptyDir(d string) bool {
	empty := true
	filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			empty = false
			return filepath.SkipAll
		}
		return nil
	})
	return empty
}

// argFile is a javac parameter file: paths are quoted (spaces in the project path).
func argFile(paths []string) string {
	var sb strings.Builder
	for _, p := range paths {
		sb.WriteString(`"` + strings.ReplaceAll(filepath.ToSlash(p), `"`, `\"`) + "\"\n")
	}
	return sb.String()
}

// argFileRel is a d8 parameter file: no quotes, paths relative to base.
func argFileRel(paths []string, base string) string {
	var sb strings.Builder
	for _, p := range paths {
		if rel, err := filepath.Rel(base, p); err == nil {
			p = rel
		}
		sb.WriteString(filepath.ToSlash(p) + "\n")
	}
	return sb.String()
}

// ensureKey returns a signing key kept outside the project (it survives deleting the repository):
// release is for the APK, upload is the Google Play upload key.
func (b *Build) ensureKey(kind, cn string) (string, string, error) {
	dir := os.Getenv("FP_SIGNING_DIR")
	if dir == "" {
		dir = defaultSigningDir()
	}
	ks, pass := filepath.Join(dir, kind+".p12"), filepath.Join(dir, kind+".pass")
	if exists(ks) && exists(pass) {
		return ks, pass, nil
	}
	if exists(ks) || exists(pass) {
		return "", "", fail("%s contains only one of %s.p12 / %s.pass. Nothing is overwritten; restore the pair from your backup.", dir, kind, kind)
	}
	logf("Creating a signing key (once): %s", ks)
	os.MkdirAll(dir, 0o700)
	secret := make([]byte, 24)
	if _, err := randRead(secret); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(pass, []byte(hexString(secret)), 0o600); err != nil {
		return "", "", err
	}
	if err := run(cmdOpt{}, b.java("keytool"), "-genkeypair", "-keystore", ks, "-storetype", "PKCS12", "-storepass:file", pass,
		"-alias", "familyplanner", "-keyalg", "RSA", "-keysize", "4096", "-validity", "10950", "-dname", "CN="+cn+", O=Local build"); err != nil {
		os.Remove(pass)
		return "", "", fail("keytool could not create the key")
	}
	os.Chmod(ks, 0o600)
	warnf("Back up the folder %s. Without this key a new version will not install over the existing one (and will not upload to Play).", dir)
	return ks, pass, nil
}

// ---------------------------------------------------------------- APK as zip

type zipAdd struct{ src, name string }

// apkAdd copies the base.apk entries with their original compression method (resources.arsc
// must stay STORED) and adds files; .so files are stored uncompressed so Android can load them
// directly from the APK. Entry times are fixed (1980-01-01) for reproducibility.
func apkAdd(in, out string, add []zipAdd) error {
	zr, err := zip.OpenReader(in)
	if err != nil {
		return err
	}
	defer zr.Close()
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	skip := map[string]bool{}
	for _, a := range add {
		skip[a.name] = true
	}
	for _, e := range zr.File {
		if skip[e.Name] {
			continue
		}
		rc, err := e.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return err
		}
		if err := zipPut(zw, e.Name, data, e.Method == zip.Store); err != nil {
			return err
		}
	}
	for _, a := range add {
		data, err := os.ReadFile(a.src)
		if err != nil {
			return err
		}
		if err := zipPut(zw, a.name, data, strings.HasSuffix(a.name, ".so")); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return f.Close()
}

var zipEpoch = mustTime("1980-01-01T00:00:00Z")

func zipPut(zw *zip.Writer, name string, data []byte, stored bool) error {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: zipEpoch}
	if stored {
		h.Method = zip.Store
		h.CRC32 = crc32.ChecksumIEEE(data)
		h.UncompressedSize64 = uint64(len(data))
		h.CompressedSize64 = uint64(len(data))
	}
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, bytes.NewReader(data))
	return err
}

// ---------------------------------------------------------------- AAB (Google Play)

// finishAAB: base module from protobuf resources, dex and .so → bundletool → signing with the upload key.
func (b *Build) finishAAB(out, protoAPK string, add []zipAdd, env []string) (string, error) {
	jar, err := b.fetch("bundletool")
	if err != nil {
		return "", err
	}
	logf("Base module for bundletool")
	zr, err := zip.OpenReader(protoAPK)
	if err != nil {
		return "", err
	}
	mod := filepath.Join(out, "base.zip")
	f, err := os.Create(mod)
	if err != nil {
		zr.Close()
		return "", err
	}
	zw := zip.NewWriter(f)
	for _, e := range zr.File {
		name := e.Name
		switch {
		case name == "AndroidManifest.xml":
			name = "manifest/AndroidManifest.xml"
		case name == "resources.pb" || strings.HasPrefix(name, "res/") || strings.HasPrefix(name, "assets/"):
		default:
			name = "root/" + name
		}
		rc, err := e.Open()
		if err != nil {
			zr.Close()
			return "", err
		}
		data, _ := io.ReadAll(rc)
		rc.Close()
		if err := zipPut(zw, name, data, false); err != nil {
			zr.Close()
			return "", err
		}
	}
	zr.Close()
	for _, a := range add {
		name := a.name
		if name == "classes.dex" {
			name = "dex/classes.dex"
		}
		data, err := os.ReadFile(a.src)
		if err != nil {
			return "", err
		}
		if err := zipPut(zw, name, data, false); err != nil {
			return "", err
		}
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	f.Close()
	// Libraries are compressed and extracted at install time (extractNativeLibs=true):
	// then .so alignment inside the APK is not required on any device.
	cfg := filepath.Join(out, "BundleConfig.json")
	os.WriteFile(cfg, []byte(`{"compression":{"uncompressNativeLibraries":{"enabled":false}}}`), 0o644)
	unsigned := filepath.Join(out, "unsigned.aab")
	if err := run(cmdOpt{env: env}, b.java("java"), "-jar", jar, "build-bundle", "--modules="+mod, "--output="+unsigned, "--config="+cfg, "--overwrite"); err != nil {
		return "", fail("bundletool build-bundle failed")
	}
	ks, pass, err := b.ensureKey("upload", "Family Planner upload")
	if err != nil {
		return "", err
	}
	aab := filepath.Join(b.Dist, "FamilyPlanner-"+b.Version+".aab")
	if err := run(cmdOpt{env: env}, b.java("jarsigner"), "-keystore", ks, "-storetype", "PKCS12", "-storepass:file", pass,
		"-sigalg", "SHA256withRSA", "-digestalg", "SHA-256", "-signedjar", aab, unsigned, "familyplanner"); err != nil {
		return "", fail("jarsigner did not sign the .aab")
	}
	if err := run(cmdOpt{env: env}, b.java("java"), "-jar", jar, "validate", "--bundle="+aab); err != nil {
		return "", fail("bundletool validate: the .aab did not pass validation")
	}
	return aab, nil
}
