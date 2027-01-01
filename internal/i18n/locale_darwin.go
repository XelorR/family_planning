//go:build darwin && cgo

package i18n

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

// The user's first preferred language ("ru-RU", "en-US"). A GUI app on macOS
// does not get LANG, so CoreFoundation is asked instead.
static char* fp_preferred_language(void) {
	CFArrayRef langs = CFLocaleCopyPreferredLanguages();
	if (langs == NULL) return NULL;
	char* out = NULL;
	if (CFArrayGetCount(langs) > 0) {
		CFStringRef s = (CFStringRef)CFArrayGetValueAtIndex(langs, 0);
		char buf[64];
		if (CFStringGetCString(s, buf, sizeof buf, kCFStringEncodingUTF8)) out = strdup(buf);
	}
	CFRelease(langs);
	return out;
}
*/
import "C"

import (
	"os"
	"unsafe"
)

func systemLocales() []string {
	out := []string{overrideLocale()}
	if p := C.fp_preferred_language(); p != nil {
		out = append(out, C.GoString(p))
		C.free(unsafe.Pointer(p))
	}
	return append(out, os.Getenv("LC_ALL"), os.Getenv("LANG"))
}
