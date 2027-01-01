// Package fonts holds the fonts embedded in the program for printing and PDF.
//
// DejaVu Sans (Bitstream Vera license / public domain, see LICENSE-DejaVu.txt):
// Cyrillic (including yo), dashes, arrows and "✓". The same file is used for text
// measurement, the preview and the PDF, so the sheet looks identical everywhere.
package fonts

import _ "embed"

//go:embed DejaVuSans.ttf
var Regular []byte

//go:embed DejaVuSans-Bold.ttf
var Bold []byte
