// Package fonts — шрифты, встроенные в программу для печати и PDF.
//
// DejaVu Sans (лицензия Bitstream Vera / public domain, см. LICENSE-DejaVu.txt):
// кириллица, «ё», тире, стрелки и «✓». Один и тот же файл используется для
// измерения текста, предпросмотра и PDF, поэтому лист выглядит одинаково везде.
package fonts

import _ "embed"

//go:embed DejaVuSans.ttf
var Regular []byte

//go:embed DejaVuSans-Bold.ttf
var Bold []byte
