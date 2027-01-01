//go:build android

package main

import "encoding/json"

// systemLocaleHint is the Android language (Locale.getDefault()): there is no LANG there.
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
