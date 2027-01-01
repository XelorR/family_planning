//go:build windows

package i18n

import (
	"syscall"
	"unsafe"
)

var (
	kernel32                        = syscall.NewLazyDLL("kernel32.dll")
	procGetUserPreferredUILanguages = kernel32.NewProc("GetUserPreferredUILanguages")
	procGetUserDefaultLocaleName    = kernel32.NewProc("GetUserDefaultLocaleName")
)

const muiLanguageName = 0x8 // MUI_LANGUAGE_NAME: return names like "es-ES" rather than LANGIDs

// Windows: the user's display (UI) language first, e.g. "es-ES" for a Spanish Windows.
// The regional format (GetUserDefaultLocaleName) is only a fallback: an English Windows
// with Russian number and date formats should still get the English interface.
func systemLocales() []string {
	out := []string{overrideLocale()}
	if ui := preferredUILanguage(); ui != "" {
		out = append(out, ui)
	}
	buf := make([]uint16, 85) // LOCALE_NAME_MAX_LENGTH
	if r, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); r != 0 {
		out = append(out, syscall.UTF16ToString(buf))
	}
	return out
}

// preferredUILanguage returns the first entry of the user's preferred UI languages
// (a double-NUL-terminated list), or "" if the API is unavailable or fails.
func preferredUILanguage() string {
	if procGetUserPreferredUILanguages.Find() != nil {
		return ""
	}
	var num uint32
	size := uint32(256)
	buf := make([]uint16, size)
	r, _, _ := procGetUserPreferredUILanguages.Call(muiLanguageName,
		uintptr(unsafe.Pointer(&num)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 || num == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf) // stops at the first NUL: the first language
}
