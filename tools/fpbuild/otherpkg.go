package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// ================================================================ Windows: zip, winget, scoop

var wingetArch = map[string]string{"amd64": "x64", "arm64": "arm64"}
var scoopArch = map[string]string{"amd64": "64bit", "arm64": "arm64"}

const wingetID = "FamilyPlanner.FamilyPlanner"

// pkgWinZip — переносимая версия: один FamilyPlanner.exe в zip (из него же ставят winget и scoop).
func (b *Build) pkgWinZip(t Target) (string, error) {
	exePath := b.out[t.String()]
	if exePath == "" {
		return "", fail("нет сборки %s", t)
	}
	out := filepath.Join(b.Dist, b.distName(t, ".zip"))
	f, err := os.Create(out)
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(f)
	data, err := os.ReadFile(exePath)
	if err != nil {
		return "", err
	}
	if err := zipPut(zw, "FamilyPlanner.exe", data, false); err != nil {
		return "", err
	}
	if lic, err := os.ReadFile(filepath.Join(b.Root, "LICENSE")); err == nil {
		if err := zipPut(zw, "LICENSE.txt", lic, false); err != nil {
			return "", err
		}
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	return out, f.Close()
}

func (b *Build) releaseURL() string {
	if u := strings.TrimRight(os.Getenv("FP_RELEASE_URL"), "/"); u != "" {
		return u
	}
	warnf("FP_RELEASE_URL не задан: в манифестах адрес-заглушка %s/releases/download/v%s — замените перед публикацией", homepage, b.Version)
	return homepage + "/releases/download/v" + b.Version
}

// winZips — zip всех собранных архитектур Windows этой версии (для общего манифеста).
func (b *Build) winZips(t Target) (map[string]string, error) {
	if _, err := os.Stat(filepath.Join(b.Dist, b.distName(t, ".zip"))); err != nil {
		if _, err := b.pkgWinZip(t); err != nil {
			return nil, err
		}
	}
	res := map[string]string{}
	for _, a := range platformArchs[Windows] {
		p := filepath.Join(b.Dist, b.distName(Target{OS: Windows, Arch: a}, ".zip"))
		if sha, err := sha256File(p); err == nil {
			res[a] = sha + "|" + filepath.Base(p)
		}
	}
	return res, nil
}

func (b *Build) pkgWinget(t Target) (string, error) {
	zips, err := b.winZips(t)
	if err != nil {
		return "", err
	}
	url := b.releaseURL()
	dir := filepath.Join(b.Dist, "winget", "manifests", "f", "FamilyPlanner", "FamilyPlanner", b.Version)
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o755)
	const mv = "1.6.0"
	head := func(kind string) string {
		return fmt.Sprintf("# yaml-language-server: $schema=https://aka.ms/winget-manifest.%s.%s.schema.json\n\nPackageIdentifier: %s\nPackageVersion: %s\n", kind, mv, wingetID, b.Version)
	}
	var inst strings.Builder
	inst.WriteString(head("installer"))
	inst.WriteString("InstallerType: zip\nNestedInstallerType: portable\nNestedInstallerFiles:\n  - RelativeFilePath: FamilyPlanner.exe\n    PortableCommandAlias: family-planner\nInstallers:\n")
	archs := sortedKeys(zips)
	for _, a := range archs {
		sha, name, _ := strings.Cut(zips[a], "|")
		fmt.Fprintf(&inst, "  - Architecture: %s\n    InstallerUrl: %s/%s\n    InstallerSha256: %s\n", wingetArch[a], url, name, strings.ToUpper(sha))
	}
	inst.WriteString("ManifestType: installer\nManifestVersion: " + mv + "\n")
	files := map[string]string{
		wingetID + ".yaml":           head("version") + "DefaultLocale: en-US\nManifestType: version\nManifestVersion: " + mv + "\n",
		wingetID + ".installer.yaml": inst.String(),
		wingetID + ".locale.en-US.yaml": head("defaultLocale") + fmt.Sprintf("PackageLocale: en-US\nPublisher: Family Planner\nPackageName: Family Planner\nPackageUrl: %s\nLicense: %s\nShortDescription: %s\nManifestType: defaultLocale\nManifestVersion: %s\n",
			homepage, pkgLicense(), pkgSummary, mv),
		wingetID + ".locale.ru-RU.yaml": head("locale") + fmt.Sprintf("PackageLocale: ru-RU\nPackageName: Семейный планировщик\nShortDescription: %s\nManifestType: locale\nManifestVersion: %s\n", pkgSummaryRU, mv),
	}
	for n, c := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(c), 0o644); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func (b *Build) pkgScoop(t Target) (string, error) {
	zips, err := b.winZips(t)
	if err != nil {
		return "", err
	}
	url := b.releaseURL()
	arch := map[string]any{}
	for _, a := range sortedKeys(zips) {
		sha, name, _ := strings.Cut(zips[a], "|")
		arch[scoopArch[a]] = map[string]string{"url": url + "/" + name, "hash": sha}
	}
	m := map[string]any{
		"version":      b.Version,
		"description":  pkgSummary,
		"homepage":     homepage,
		"license":      pkgLicense(),
		"architecture": arch,
		"bin":          [][]string{{"FamilyPlanner.exe", binName}},
		"shortcuts":    [][]string{{"FamilyPlanner.exe", appName}},
	}
	data, _ := json.MarshalIndent(m, "", "    ")
	dir := filepath.Join(b.Dist, "scoop")
	os.MkdirAll(dir, 0o755)
	out := filepath.Join(dir, binName+".json")
	return out, os.WriteFile(out, append(data, '\n'), 0o644)
}

func sortedKeys(m map[string]string) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

// ================================================================ macOS: zip, dmg

// Результат сборки macOS уже zip (ditto) — формат «zip» его и возвращает.
func (b *Build) pkgMacZip(t Target) (string, error) {
	out := filepath.Join(b.Dist, b.distName(t, ".zip"))
	if !exists(out) {
		return "", fail("нет %s", filepath.Base(out))
	}
	return out, nil
}

func (b *Build) pkgDMG(t Target) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", skip("dmg создаётся только на Mac (hdiutil)")
	}
	app := b.out[t.String()]
	src := filepath.Join(b.BuildDir, "dmg-"+t.Arch)
	os.RemoveAll(src)
	os.MkdirAll(src, 0o755)
	if err := run(cmdOpt{}, "ditto", app, filepath.Join(src, "FamilyPlanner.app")); err != nil {
		return "", err
	}
	os.Symlink("/Applications", filepath.Join(src, "Applications"))
	out := filepath.Join(b.Dist, b.distName(t, ".dmg"))
	if err := run(cmdOpt{}, "hdiutil", "create", "-volname", appName, "-srcfolder", src, "-ov", "-format", "UDZO", out); err != nil {
		return "", err
	}
	return out, nil
}
