//go:build windows

package i18n

import (
	"syscall"
	"unsafe"
)

var procGetUserDefaultLocaleName = syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultLocaleName")

// Windows: язык пользователя (GetUserDefaultLocaleName, например «ru-RU»).
func systemLocales() []string {
	buf := make([]uint16, 85) // LOCALE_NAME_MAX_LENGTH
	r, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return []string{overrideLocale()}
	}
	return []string{overrideLocale(), syscall.UTF16ToString(buf)}
}
