//go:build !windows && !(darwin && cgo)

package i18n

import (
	"os"
	"strings"
)

// Linux и Android: LANGUAGE (список через «:»), затем LC_ALL, LC_MESSAGES, LANG.
// На Android переменных обычно нет — язык приходит из Java через SetSystemLocale.
func systemLocales() []string {
	out := []string{overrideLocale()}
	if v := os.Getenv("LANGUAGE"); v != "" {
		out = append(out, strings.Split(v, ":")[0])
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		out = append(out, os.Getenv(k))
	}
	return out
}
