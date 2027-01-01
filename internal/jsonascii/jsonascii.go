// Package jsonascii encodes JSON using ASCII only (\uXXXX with surrogate pairs).
// It is needed for JNI: "modified UTF-8" encodes characters outside the BMP differently from regular UTF-8.
package jsonascii

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf16"
)

func Marshal(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	var sb strings.Builder
	for _, r := range string(b) {
		switch {
		case r < 0x80:
			sb.WriteRune(r)
		case r > 0xffff:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&sb, `\u%04x\u%04x`, r1, r2)
		default:
			fmt.Fprintf(&sb, `\u%04x`, r)
		}
	}
	return sb.String()
}
