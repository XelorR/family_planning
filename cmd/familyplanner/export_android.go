//go:build android

package main

import (
	"encoding/json"
	"errors"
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
	var r struct{ State, Message string }
	if json.Unmarshal(raw, &r) == nil && r.State == "error" {
		return errors.New(r.Message)
	}
	return nil
}

func printHint() string {
	return "Открыт системный диалог печати. Там же можно выбрать «Сохранить как PDF»."
}
