//go:build android

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// saveDirs — общая папка «Download» (нужен доступ к файлам, который приложение
// получает при выборе папки данных), затем личная папка приложения — она доступна всегда.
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

// afterSave сообщает медиасканеру о новом файле, чтобы он сразу появился в «Файлах».
func afterSave(path string) { _, _ = javaCall("scan", map[string]string{"path": path}) }

// printPDF открывает системный диалог печати Android (PrintManager) с готовым листом.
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

// platformSave — Android 10+: PDF сразу в общую папку Download через MediaStore.
// Разрешения на файлы для этого не нужны (важно для сборки Google Play).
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
		return "", false, nil // Android 8–9: обычная запись в папку
	}
	if r.State != "ok" {
		return "", true, errors.New(javaErr(r.Message, r.Detail))
	}
	return r.Path, true, nil
}

func printHint() string {
	return T("The system print dialog is open. You can also choose “Save as PDF” there.")
}
