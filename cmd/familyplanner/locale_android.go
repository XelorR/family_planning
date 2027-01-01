//go:build android

package main

import "encoding/json"

// systemLocaleHint — язык Android (Locale.getDefault()): переменных LANG там нет.
func systemLocaleHint() string {
	raw, err := javaCall("locale", nil)
	if err != nil {
		return ""
	}
	var r struct{ Tag string }
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	return r.Tag
}
