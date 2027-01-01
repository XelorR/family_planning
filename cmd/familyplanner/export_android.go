//go:build android

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// saveDirs: the shared "Download" folder (requires the file access the app gets
// when a data folder is chosen), then the app's private folder, which is always available.
func saveDirs() []string {
	var out []string
	for _, m := range []string{"downloadsDir", "appFilesDir"} {
		raw, err := javaCall(m, nil)
		if err != nil {
			continue
		}
		var r struct{ Path string }
		if json.Unmarshal(raw, &r) == nil && r.Path != "" {
			out = append(out, r.Path)
		}
	}
	return out
}

// afterSave tells the media scanner about the new file so it shows up in "Files" immediately.
func afterSave(path string) { _, _ = javaCall("scan", map[string]string{"path": path}) }

// printPDF opens the Android system print dialog (PrintManager) with the finished sheet.
func printPDF(path, name string, landscape bool) error {
	raw, err := javaCall("print", map[string]any{"path": path, "name": name, "landscape": landscape})
	if err != nil {
		return err
	}
	var r struct{ State, Message, Detail string }
	if json.Unmarshal(raw, &r) == nil && r.State == "error" {
		return errors.New(javaErr(r.Message, r.Detail))
	}
	return nil
}

func javaErr(msg, detail string) string {
	if detail != "" {
		return T(msg) + ": " + detail
	}
	return T(msg)
}

// platformSave: on Android 10+ the PDF goes straight to the shared Download folder via MediaStore.
// No file permissions are needed for this (important for the Google Play build).
func platformSave(name string, b []byte) (string, bool, error) {
	dir := printCacheDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false, nil
	}
	tmp := filepath.Join(dir, name)
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return "", false, nil
	}
	defer os.Remove(tmp)
	raw, err := javaCall("saveDownload", map[string]string{"path": tmp, "name": name})
	if err != nil {
		return "", false, nil
	}
	var r struct{ State, Path, Message, Detail string }
	if json.Unmarshal(raw, &r) != nil || r.State == "unsupported" {
		return "", false, nil // Android 8–9: regular write to a folder
	}
	if r.State != "ok" {
		return "", true, errors.New(javaErr(r.Message, r.Detail))
	}
	return r.Path, true, nil
}

func printHint() string {
	return T("The system print dialog is open. You can also choose “Save as PDF” there.")
}
