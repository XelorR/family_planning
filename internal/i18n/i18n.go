// Package i18n provides the interface languages: English and Russian.
//
// A message key is the English text itself; the Russian translation lives in ru.go.
// The code stays readable without identifier tables, and TestCatalog checks
// that every T("…") and F("…") in the program has a translation and that no
// string outside this package contains Cyrillic.
package i18n

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// Language names are written in the languages themselves and are not translated.
const (
	NameEN = "English"
	NameRU = "Русский"
)

// Lang is an interface language. Auto follows the operating system.
type Lang string

const (
	Auto Lang = ""
	EN   Lang = "en"
	RU   Lang = "ru"
)

var cur atomic.Value // Lang

func init() { cur.Store(EN) }

// Set selects a language. Auto, and any unknown value (e.g. a hand-edited config),
// follows the system: Russian and English are used as is, anything else falls back to English.
func Set(l Lang) Lang {
	if l != EN && l != RU {
		l = Detect()
	}
	cur.Store(l)
	return l
}

// Current is the effective language (never Auto).
func Current() Lang { return cur.Load().(Lang) }

// T translates a message into the current language. Unknown keys are returned as is.
func T(msg string) string {
	if Current() == RU {
		if s, ok := ru[msg]; ok {
			return s
		}
	}
	return msg
}

// N marks a string as a translation key without translating it now: for error and
// state texts that are created in advance and translated with T when shown.
// The catalog test finds such keys the same way as T("…").
func N(msg string) string { return msg }

// F is T with argument substitution (fmt.Sprintf).
func F(format string, args ...any) string { return fmt.Sprintf(T(format), args...) }

// Parse converts a system language tag (ru_RU.UTF-8, ru-RU, ru, es-ES, vi_VN, zh-Hans-CN)
// into a Lang. Only English and Russian have translations; every other language,
// including ones we cannot recognize, falls back to English.
func Parse(tag string) Lang {
	if l, ok := parseSupported(tag); ok {
		return l
	}
	return EN
}

// parseSupported returns the language for a tag and whether it is one we translate.
func parseSupported(tag string) (Lang, bool) {
	switch primary(tag) {
	case "ru":
		return RU, true
	case "en":
		return EN, true
	}
	return EN, false
}

// primary returns the lower-case primary language subtag: "ru" for "ru_RU.UTF-8".
func primary(tag string) string {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if i := strings.IndexAny(tag, "_-.@"); i >= 0 {
		tag = tag[:i]
	}
	return tag
}

// noLocale reports values that mean "no localization" rather than a language:
// empty, C, POSIX, C.UTF-8 and the like. They are skipped while detecting.
func noLocale(tag string) bool {
	p := primary(tag)
	return p == "" || p == "c" || p == "posix"
}

// SystemTag is the first meaningful language tag reported by the operating system
// ("" if there is none). It is used to explain the English fallback in Settings.
func SystemTag() string {
	for _, t := range systemLocales() {
		if t = strings.TrimSpace(t); !noLocale(t) {
			return t
		}
	}
	return ""
}

// Detect returns the system language. Russian and English are used as is; any other
// system language (Spanish, Vietnamese, ...) or a failed detection falls back to English.
func Detect() Lang { return Parse(SystemTag()) }

// SystemSupported reports whether the system language has a translation. False means
// the interface fell back to English because the system language is, e.g., Spanish.
func SystemSupported() bool {
	t := SystemTag()
	if t == "" {
		return true // nothing detected: English is the expected default, not a fallback
	}
	_, ok := parseSupported(t)
	return ok
}

// SetSystemLocale sets the system language from outside (Android: from Java before the first frame).
func SetSystemLocale(tag string) { sysOverride.Store(tag) }

var sysOverride atomic.Value // string

func overrideLocale() string {
	if v, ok := sysOverride.Load().(string); ok {
		return v
	}
	return ""
}
