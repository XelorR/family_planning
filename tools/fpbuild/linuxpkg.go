package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	pkgSummary   = "Day planner for the whole family"
	pkgSummaryRU = "План дня для всей семьи"
	pkgDescr     = "A day grid with family members in columns: drag a frame to create one event for several people, print a black-and-white A4 sheet. Data is plain JSON files in a folder synced by Syncthing; optional end-to-end encrypted real-time sync through your own server."
)

func pkgLicense() string {
	if l := os.Getenv("FP_LICENSE"); l != "" {
		return l
	}
	return "GPL-3.0-only" // see LICENSE
}

func maintainer() string {
	if m := os.Getenv("FP_MAINTAINER"); m != "" {
		return m
	}
	return "Family Planner <family-planner@localhost>"
}

// pfile is a package file: a path without the leading "/".
type pfile struct {
	path string
	mode int64
	data []byte
}

// linuxTree returns the files for /usr from the build folder.
func (b *Build) linuxTree(t Target) ([]pfile, error) {
	stage := b.out[t.String()]
	if stage == "" {
		stage = b.linuxStage(t)
	}
	var fs []pfile
	add := func(src, dst string, mode int64) error {
		d, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		fs = append(fs, pfile{dst, mode, d})
		return nil
	}
	if err := add(filepath.Join(stage, binName), "usr/bin/"+binName, 0o755); err != nil {
		return nil, err
	}
	if err := add(filepath.Join(stage, appID+".desktop"), "usr/share/applications/"+appID+".desktop", 0o644); err != nil {
		return nil, err
	}
	if err := add(filepath.Join(stage, appID+".metainfo.xml"), "usr/share/metainfo/"+appID+".metainfo.xml", 0o644); err != nil {
		return nil, err
	}
	// License text: /usr/share/licenses (Fedora, openSUSE, Arch) and /usr/share/doc (Debian)
	if lic, err := os.ReadFile(filepath.Join(b.Root, "LICENSE")); err == nil {
		fs = append(fs, pfile{"usr/share/licenses/" + binName + "/LICENSE", 0o644, lic},
			pfile{"usr/share/doc/" + binName + "/copyright", 0o644, lic})
	}
	icons, _ := filepath.Glob(filepath.Join(stage, "icons", "*", "apps", appID+".png"))
	for _, ic := range icons {
		size := filepath.Base(filepath.Dir(filepath.Dir(ic)))
		if err := add(ic, "usr/share/icons/hicolor/"+size+"/apps/"+appID+".png", 0o644); err != nil {
			return nil, err
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].path < fs[j].path })
	return fs, nil
}

// dirsOf returns all parent folders of the files (for deb and Arch).
func dirsOf(fs []pfile) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range fs {
		for d := path.Dir(f.path); d != "." && d != "/"; d = path.Dir(d) {
			if !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	sort.Strings(out)
	return out
}

// ---------------------------------------------------------------- dependencies from the ELF

type elfDeps struct {
	libs  []string // DT_NEEDED
	glibc string   // highest required GLIBC_x.y version
	vers  []string // libc.so.6(GLIBC_2.34) and so on, for rpm
}

func readELFDeps(bin string) (elfDeps, error) {
	var d elfDeps
	f, err := elf.Open(bin)
	if err != nil {
		return d, err
	}
	defer f.Close()
	d.libs, _ = f.ImportedLibraries()
	sort.Strings(d.libs)
	syms, _ := f.ImportedSymbols()
	seen := map[string]bool{}
	for _, s := range syms {
		if strings.HasPrefix(s.Version, "GLIBC_") && s.Library != "" {
			k := s.Library + "(" + s.Version + ")"
			if !seen[k] {
				seen[k] = true
				d.vers = append(d.vers, k)
			}
			v := strings.TrimPrefix(s.Version, "GLIBC_")
			if verLess(d.glibc, v) {
				d.glibc = v
			}
		}
	}
	sort.Strings(d.vers)
	return d, nil
}

func verLess(a, b string) bool {
	if a == "" {
		return b != ""
	}
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

var debPkgOf = map[string]string{
	"libc.so.6": "libc6", "libm.so.6": "libc6", "libpthread.so.0": "libc6", "libdl.so.2": "libc6", "librt.so.1": "libc6",
	"libwayland-client.so.0": "libwayland-client0", "libwayland-cursor.so.0": "libwayland-cursor0", "libwayland-egl.so.1": "libwayland-egl1",
	"libX11.so.6": "libx11-6", "libX11-xcb.so.1": "libx11-xcb1", "libXcursor.so.1": "libxcursor1", "libxcb.so.1": "libxcb1",
	"libxkbcommon.so.0": "libxkbcommon0", "libxkbcommon-x11.so.0": "libxkbcommon-x11-0",
	"libEGL.so.1": "libegl1", "libGLESv2.so.2": "libgles2", "libvulkan.so.1": "libvulkan1",
}

var archPkgOf = map[string]string{
	"libc.so.6": "glibc", "libm.so.6": "glibc", "libpthread.so.0": "glibc", "libdl.so.2": "glibc", "librt.so.1": "glibc",
	"libwayland-client.so.0": "wayland", "libwayland-cursor.so.0": "wayland", "libwayland-egl.so.1": "wayland",
	"libX11.so.6": "libx11", "libX11-xcb.so.1": "libx11", "libXcursor.so.1": "libxcursor", "libxcb.so.1": "libxcb",
	"libxkbcommon.so.0": "libxkbcommon", "libxkbcommon-x11.so.0": "libxkbcommon-x11",
	"libEGL.so.1": "libglvnd", "libGLESv2.so.2": "libglvnd", "libvulkan.so.1": "vulkan-icd-loader",
}

func mapDeps(libs []string, m map[string]string, fmtName string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range libs {
		p, ok := m[l]
		if !ok {
			warnf("%s: no known package for %s; dependency not declared", fmtName, l)
			continue
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func (b *Build) binDeps(t Target) (elfDeps, error) {
	stage := b.out[t.String()]
	if stage == "" {
		stage = b.linuxStage(t)
	}
	d, err := readELFDeps(filepath.Join(stage, binName))
	if err != nil {
		return d, fail("could not read the program's dependencies: %v", err)
	}
	return d, nil
}

// ---------------------------------------------------------------- tar

type tarEntry struct {
	name string
	mode int64
	dir  bool
	data []byte
}

func writeTarGz(entries []tarEntry, mtime time.Time) ([]byte, error) {
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: e.mode, ModTime: mtime, Uname: "root", Gname: "root", Format: tar.FormatGNU}
		if e.dir {
			h.Typeflag = tar.TypeDir
		} else {
			h.Typeflag, h.Size = tar.TypeReg, int64(len(e.data))
		}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if !e.dir {
			if _, err := tw.Write(e.data); err != nil {
				return nil, err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ================================================================ .deb

var debArch = map[string]string{"amd64": "amd64", "arm64": "arm64", "ppc64le": "ppc64el"}

func (b *Build) pkgDeb(t Target) (string, error) {
	fs, err := b.linuxTree(t)
	if err != nil {
		return "", err
	}
	d, err := b.binDeps(t)
	if err != nil {
		return "", err
	}
	deps := mapDeps(d.libs, debPkgOf, "deb")
	for i, p := range deps {
		if p == "libc6" && d.glibc != "" {
			deps[i] = "libc6 (>= " + d.glibc + ")"
		}
	}
	out := filepath.Join(b.Dist, fmt.Sprintf("%s_%s_%s.deb", binName, b.Version, debArch[t.Arch]))
	data, err := buildDeb(debMeta{Version: b.Version, Arch: debArch[t.Arch], Depends: deps,
		Recommends: []string{"zenity | kdialog"}, Maintainer: maintainer()}, fs, sourceEpoch())
	if err != nil {
		return "", err
	}
	return out, os.WriteFile(out, data, 0o644)
}

type debMeta struct {
	Version, Arch, Maintainer string
	Depends, Recommends       []string
}

func buildDeb(m debMeta, fs []pfile, mtime time.Time) ([]byte, error) {
	var size int64
	var md5s strings.Builder
	var data []tarEntry
	data = append(data, tarEntry{name: "./", mode: 0o755, dir: true})
	for _, d := range dirsOf(fs) {
		data = append(data, tarEntry{name: "./" + d + "/", mode: 0o755, dir: true})
	}
	for _, f := range fs {
		data = append(data, tarEntry{name: "./" + f.path, mode: f.mode, data: f.data})
		size += int64(len(f.data))
		fmt.Fprintf(&md5s, "%x  %s\n", md5.Sum(f.data), f.path)
	}
	var ctl strings.Builder
	fmt.Fprintf(&ctl, "Package: %s\nVersion: %s\nArchitecture: %s\nMaintainer: %s\nInstalled-Size: %d\n", binName, m.Version, m.Arch, m.Maintainer, (size+1023)/1024)
	if len(m.Depends) > 0 {
		fmt.Fprintf(&ctl, "Depends: %s\n", strings.Join(m.Depends, ", "))
	}
	if len(m.Recommends) > 0 {
		fmt.Fprintf(&ctl, "Recommends: %s\n", strings.Join(m.Recommends, ", "))
	}
	fmt.Fprintf(&ctl, "Section: utils\nPriority: optional\nHomepage: %s\nDescription: %s\n", homepage, pkgSummary)
	for _, ln := range wrap(pkgDescr, 76) {
		fmt.Fprintf(&ctl, " %s\n", ln)
	}
	control, err := writeTarGz([]tarEntry{
		{name: "./", mode: 0o755, dir: true},
		{name: "./control", mode: 0o644, data: []byte(ctl.String())},
		{name: "./md5sums", mode: 0o644, data: []byte(md5s.String())},
	}, mtime)
	if err != nil {
		return nil, err
	}
	payload, err := writeTarGz(data, mtime)
	if err != nil {
		return nil, err
	}
	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	for _, m := range []struct {
		name string
		data []byte
	}{{"debian-binary", []byte("2.0\n")}, {"control.tar.gz", control}, {"data.tar.gz", payload}} {
		fmt.Fprintf(&ar, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", m.name, mtime.Unix(), 0, 0, "100644", len(m.data))
		ar.Write(m.data)
		if len(m.data)%2 == 1 {
			ar.WriteByte('\n')
		}
	}
	return ar.Bytes(), nil
}

func wrap(s string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && len(line)+1+len(word) > w {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// ================================================================ Arch Linux (.pkg.tar.gz)

var archArch = map[string]string{"amd64": "x86_64", "arm64": "aarch64", "ppc64le": "powerpc64le"}

func (b *Build) pkgArch(t Target) (string, error) {
	fs, err := b.linuxTree(t)
	if err != nil {
		return "", err
	}
	d, err := b.binDeps(t)
	if err != nil {
		return "", err
	}
	deps := mapDeps(d.libs, archPkgOf, "arch")
	out := filepath.Join(b.Dist, fmt.Sprintf("%s-%s-1-%s.pkg.tar.gz", binName, b.Version, archArch[t.Arch]))
	data, err := buildArchPkg(b.Version, archArch[t.Arch], deps, fs, sourceEpoch())
	if err != nil {
		return "", err
	}
	return out, os.WriteFile(out, data, 0o644)
}

func buildArchPkg(version, arch string, deps []string, fs []pfile, mtime time.Time) ([]byte, error) {
	var size int64
	for _, f := range fs {
		size += int64(len(f.data))
	}
	var pi strings.Builder
	fmt.Fprintf(&pi, "# Generated by fpbuild\npkgname = %s\npkgbase = %s\nxdata = pkgtype=pkg\npkgver = %s-1\npkgdesc = %s\nurl = %s\nbuilddate = %d\npackager = %s\nsize = %d\narch = %s\nlicense = %s\n",
		binName, binName, version, pkgSummary, homepage, mtime.Unix(), maintainer(), size, arch, pkgLicense())
	for _, d := range deps {
		fmt.Fprintf(&pi, "depend = %s\n", d)
	}
	pi.WriteString("optdepend = zenity: folder picker dialog (GNOME)\noptdepend = kdialog: folder picker dialog (KDE)\n")
	entries := []tarEntry{{name: ".PKGINFO", mode: 0o644, data: []byte(pi.String())}}
	for _, d := range dirsOf(fs) {
		entries = append(entries, tarEntry{name: d + "/", mode: 0o755, dir: true})
	}
	for _, f := range fs {
		entries = append(entries, tarEntry{name: f.path, mode: f.mode, data: f.data})
	}
	return writeTarGz(entries, mtime)
}

// ================================================================ .rpm (format v4, without rpmbuild)

var rpmArch = map[string]string{"amd64": "x86_64", "arm64": "aarch64", "ppc64le": "ppc64le"}

func (b *Build) pkgRPM(t Target) (string, error) {
	fs, err := b.linuxTree(t)
	if err != nil {
		return "", err
	}
	d, err := b.binDeps(t)
	if err != nil {
		return "", err
	}
	// rpm dependencies are by soname: identical for Fedora and openSUSE.
	var req []string
	for _, l := range d.libs {
		req = append(req, l+"()(64bit)")
	}
	for _, v := range d.vers {
		req = append(req, v+"(64bit)")
	}
	out := filepath.Join(b.Dist, fmt.Sprintf("%s-%s-1.%s.rpm", binName, b.Version, rpmArch[t.Arch]))
	data, err := buildRPM(rpmMeta{Version: b.Version, Release: "1", Arch: rpmArch[t.Arch], Requires: req}, fs, sourceEpoch())
	if err != nil {
		return "", err
	}
	return out, os.WriteFile(out, data, 0o644)
}

type rpmMeta struct {
	Version, Release, Arch string
	Requires               []string
}

const (
	rpmInt16       = 3
	rpmInt32       = 4
	rpmString      = 6
	rpmBin         = 7
	rpmStringArray = 8
	rpmI18NString  = 9
)

type rpmTag struct {
	tag, typ int
	val      any // string, []string, []int32, []int16, []byte
}

// rpmHeader is a header with the immutable region at the start, as rpmbuild writes it.
func rpmHeader(region int, tags []rpmTag) []byte {
	sort.Slice(tags, func(i, j int) bool { return tags[i].tag < tags[j].tag })
	var store bytes.Buffer
	type ent struct{ tag, typ, off, cnt int32 }
	var idx []ent
	align := func(n int) {
		for store.Len()%n != 0 {
			store.WriteByte(0)
		}
	}
	for _, t := range tags {
		var cnt int
		switch v := t.val.(type) {
		case string:
			idx = append(idx, ent{int32(t.tag), int32(t.typ), int32(store.Len()), 1})
			store.WriteString(v)
			store.WriteByte(0)
			continue
		case []string:
			cnt = len(v)
			idx = append(idx, ent{int32(t.tag), int32(t.typ), int32(store.Len()), int32(cnt)})
			for _, s := range v {
				store.WriteString(s)
				store.WriteByte(0)
			}
		case []int32:
			align(4)
			idx = append(idx, ent{int32(t.tag), int32(t.typ), int32(store.Len()), int32(len(v))})
			binary.Write(&store, binary.BigEndian, v)
		case []int16:
			align(2)
			idx = append(idx, ent{int32(t.tag), int32(t.typ), int32(store.Len()), int32(len(v))})
			binary.Write(&store, binary.BigEndian, v)
		case []byte:
			idx = append(idx, ent{int32(t.tag), int32(t.typ), int32(store.Len()), int32(len(v))})
			store.Write(v)
		}
	}
	il := int32(len(idx) + 1)
	// region trailer: a copy of the region entry with a negative offset to the index start
	trailerOff := int32(store.Len())
	binary.Write(&store, binary.BigEndian, []int32{int32(region), rpmBin, -il * 16, 16})
	var h bytes.Buffer
	h.Write([]byte{0x8e, 0xad, 0xe8, 0x01, 0, 0, 0, 0})
	binary.Write(&h, binary.BigEndian, []int32{il, int32(store.Len())})
	binary.Write(&h, binary.BigEndian, []int32{int32(region), rpmBin, trailerOff, 16})
	for _, e := range idx {
		binary.Write(&h, binary.BigEndian, []int32{e.tag, e.typ, e.off, e.cnt})
	}
	h.Write(store.Bytes())
	return h.Bytes()
}

func cpioEntry(w *bytes.Buffer, ino int, name string, mode int64, mtime int64, data []byte) {
	fmt.Fprintf(w, "070701%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X", ino, mode, 0, 0, 1, mtime, len(data), 0, 0, 0, 0, len(name)+1, 0)
	w.WriteString(name)
	w.WriteByte(0)
	for w.Len()%4 != 0 {
		w.WriteByte(0)
	}
	w.Write(data)
	for w.Len()%4 != 0 {
		w.WriteByte(0)
	}
}

func buildRPM(m rpmMeta, fs []pfile, mtime time.Time) ([]byte, error) {
	nevr := fmt.Sprintf("%s-%s-%s", binName, m.Version, m.Release)
	mt := int32(mtime.Unix())
	// payload: cpio newc, paths with "./", in the order of the header file list
	var cpio bytes.Buffer
	var sizes, mtimes, flags, verify, devs, inodes, dirIdx []int32
	var modes, rdevs []int16
	var digests, links, users, groups, langs, basenames, dirnames []string
	dirPos := map[string]int32{}
	var total int32
	for i, f := range fs {
		mode := 0o100000 | f.mode
		cpioEntry(&cpio, i+1, "./"+f.path, mode, int64(mt), f.data)
		sum := sha256.Sum256(f.data)
		sizes = append(sizes, int32(len(f.data)))
		modes = append(modes, int16(mode))
		rdevs = append(rdevs, 0)
		mtimes = append(mtimes, mt)
		digests = append(digests, hex.EncodeToString(sum[:]))
		links = append(links, "")
		flags = append(flags, 0)
		users, groups, langs = append(users, "root"), append(groups, "root"), append(langs, "")
		verify = append(verify, -1)
		devs, inodes = append(devs, 1), append(inodes, int32(i+1))
		dir, base := "/"+path.Dir(f.path)+"/", path.Base(f.path)
		p, ok := dirPos[dir]
		if !ok {
			p = int32(len(dirnames))
			dirPos[dir] = p
			dirnames = append(dirnames, dir)
		}
		dirIdx, basenames = append(dirIdx, p), append(basenames, base)
		total += int32(len(f.data))
	}
	cpioEntry(&cpio, 0, "TRAILER!!!", 0, 0, nil)
	var pz bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&pz, gzip.BestCompression)
	gz.Write(cpio.Bytes())
	gz.Close()
	payload := pz.Bytes()
	psum := sha256.Sum256(payload)

	const lessEqRpmlib = 0x02 | 0x08 | 1<<24
	reqN := []string{"rpmlib(CompressedFileNames)", "rpmlib(FileDigests)", "rpmlib(PayloadFilesHavePrefix)"}
	reqV := []string{"3.0.4-1", "4.6.0-1", "4.0-1"}
	reqF := []int32{lessEqRpmlib, lessEqRpmlib, lessEqRpmlib}
	for _, r := range m.Requires {
		reqN, reqV, reqF = append(reqN, r), append(reqV, ""), append(reqF, 0)
	}
	evr := m.Version + "-" + m.Release
	hdr := rpmHeader(63, []rpmTag{
		{100, rpmStringArray, []string{"C"}},
		{1000, rpmString, binName}, {1001, rpmString, m.Version}, {1002, rpmString, m.Release},
		{1004, rpmI18NString, pkgSummary}, {1005, rpmI18NString, pkgDescr},
		{1006, rpmInt32, []int32{mt}}, {1007, rpmString, "localhost"}, {1009, rpmInt32, []int32{total}},
		{1014, rpmString, pkgLicense()}, {1016, rpmI18NString, "Applications/Productivity"}, {1020, rpmString, homepage},
		{1021, rpmString, "linux"}, {1022, rpmString, m.Arch},
		{1028, rpmInt32, sizes}, {1030, rpmInt16, modes}, {1033, rpmInt16, rdevs}, {1034, rpmInt32, mtimes},
		{1035, rpmStringArray, digests}, {1036, rpmStringArray, links}, {1037, rpmInt32, flags},
		{1039, rpmStringArray, users}, {1040, rpmStringArray, groups},
		{1044, rpmString, nevr + ".src.rpm"}, {1045, rpmInt32, verify},
		{1047, rpmStringArray, []string{binName, binName + "(" + strings.ReplaceAll(m.Arch, "_", "-") + ")"}},
		{1048, rpmInt32, reqF}, {1049, rpmStringArray, reqN}, {1050, rpmStringArray, reqV},
		{1064, rpmString, "4.18.0"},
		{1095, rpmInt32, devs}, {1096, rpmInt32, inodes}, {1097, rpmStringArray, langs},
		{1112, rpmInt32, []int32{8, 8}}, {1113, rpmStringArray, []string{evr, evr}},
		{1116, rpmInt32, dirIdx}, {1117, rpmStringArray, basenames}, {1118, rpmStringArray, dirnames},
		{1124, rpmString, "cpio"}, {1125, rpmString, "gzip"}, {1126, rpmString, "9"},
		{5011, rpmInt32, []int32{8}}, // SHA-256
		{5092, rpmStringArray, []string{hex.EncodeToString(psum[:])}}, {5093, rpmInt32, []int32{8}},
	})
	hs1, hs256 := sha1.Sum(hdr), sha256.Sum256(hdr)
	md := md5.New()
	md.Write(hdr)
	md.Write(payload)
	sig := rpmHeader(62, []rpmTag{
		{269, rpmString, hex.EncodeToString(hs1[:])},
		{273, rpmString, hex.EncodeToString(hs256[:])},
		{1000, rpmInt32, []int32{int32(len(hdr) + len(payload))}},
		{1004, rpmBin, md.Sum(nil)},
		{1007, rpmInt32, []int32{int32(cpio.Len())}},
	})
	var out bytes.Buffer
	lead := make([]byte, 96)
	copy(lead, []byte{0xed, 0xab, 0xee, 0xdb, 3, 0})
	binary.BigEndian.PutUint16(lead[6:], 0) // binary package
	binary.BigEndian.PutUint16(lead[8:], 1)
	copy(lead[10:76], nevr)
	binary.BigEndian.PutUint16(lead[76:], 1) // linux
	binary.BigEndian.PutUint16(lead[78:], 5) // signature in header format
	out.Write(lead)
	out.Write(sig)
	for out.Len()%8 != 0 {
		out.WriteByte(0)
	}
	out.Write(hdr)
	out.Write(payload)
	return out.Bytes(), nil
}

// ================================================================ Flatpak

var flatpakArch = map[string]string{"amd64": "x86_64", "arm64": "aarch64"}

const flatpakRuntime = "26.08" // current freedesktop stable branch; 24.08 is end-of-life

func (b *Build) pkgFlatpak(t Target) (string, error) {
	if msg := b.depsFail[(Pkg{"flatpak", t}).String()]; msg != "" {
		return "", fail("%s", msg)
	}
	fa, ok := flatpakArch[t.Arch]
	if !ok {
		return "", skip("Flatpak provides no runtime for %s", t.Arch)
	}
	if runtime.GOOS != "linux" || t.Arch != runtime.GOARCH {
		return "", skip("flatpak %s is built on Linux %s", t.Arch, t.Arch)
	}
	d, err := b.binDeps(t)
	if err == nil && verLess("2.40", d.glibc) {
		warnf("the program needs glibc %s; the Flatpak runtime %s is only known to have %s or newer: if the package fails to start, check the runtime glibc", d.glibc, flatpakRuntime, "2.40")
	}
	dir := filepath.Join(b.BuildDir, "flatpak-"+t.Arch)
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o755)
	stage := b.out[t.String()]
	manifest := filepath.Join(dir, appID+".yml")
	m := strings.NewReplacer("@RUNTIME@", flatpakRuntime, "@SOURCE@", filepath.ToSlash(stage)).Replace(flatpakManifest)
	if err := os.WriteFile(manifest, []byte(m), 0o644); err != nil {
		return "", err
	}
	if err := run(cmdOpt{}, "flatpak", "remote-add", "--user", "--if-not-exists", "flathub", "https://dl.flathub.org/repo/flathub.flatpakrepo"); err != nil {
		return "", err
	}
	repo := filepath.Join(dir, "repo")
	if err := run(cmdOpt{dir: dir}, "flatpak-builder", "--user", "--install-deps-from=flathub", "--force-clean", "--arch="+fa,
		"--repo="+repo, filepath.Join(dir, "build"), manifest); err != nil {
		return "", fail("flatpak-builder failed")
	}
	out := filepath.Join(b.Dist, b.distName(t, ".flatpak"))
	if err := run(cmdOpt{}, "flatpak", "build-bundle", "--arch="+fa, "--runtime-repo=https://dl.flathub.org/repo/flathub.flatpakrepo", repo, out, appID); err != nil {
		return "", err
	}
	return out, nil
}

// The finished program from the build folder. Home folder access is for choosing the
// Syncthing folder; network access is only for real-time sync.
const flatpakManifest = `app-id: app.familyplanner
runtime: org.freedesktop.Platform
runtime-version: '@RUNTIME@'
sdk: org.freedesktop.Sdk
command: family-planner
finish-args:
  - --share=ipc
  - --socket=wayland
  - --socket=fallback-x11
  - --device=dri
  - --share=network
  - --filesystem=home
modules:
  - name: family-planner
    buildsystem: simple
    build-commands:
      - install -Dm755 family-planner /app/bin/family-planner
      - install -Dm644 app.familyplanner.desktop /app/share/applications/app.familyplanner.desktop
      - install -Dm644 app.familyplanner.metainfo.xml /app/share/metainfo/app.familyplanner.metainfo.xml
      - for d in icons/*/; do s=$(basename "$d"); install -Dm644 "$d/apps/app.familyplanner.png" "/app/share/icons/hicolor/$s/apps/app.familyplanner.png"; done
    sources:
      - type: dir
        path: '@SOURCE@'
`
