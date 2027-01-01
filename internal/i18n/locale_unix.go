//go:build !windows && !(darwin && cgo)

package i18n

import (
	"os"
	"strings"
)

// Linux and Android: LANGUAGE (a ':'-separated list), then LC_ALL, LC_MESSAGES, LANG.
// Android usually has none of these; the language comes from Java via SetSystemLocale.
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
