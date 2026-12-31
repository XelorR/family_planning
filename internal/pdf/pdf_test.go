package pdf

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"familyplanner/internal/grid"
	"familyplanner/internal/sheet"
)

// FP_PDF_OUT=папка — сохранить образцы для проверки сторонними программами.
func TestWrite(t *testing.T) {
	out := os.Getenv("FP_PDF_OUT")
	for _, n := range []int{2, 4} {
		d, fam := sheet.Sample("2026-12-31", n)
		for _, o := range []sheet.Orientation{sheet.Portrait, sheet.Landscape} {
			for _, blank := range []bool{false, true} {
				p := sheet.Build(d, fam, grid.DefaultSettings(), d.People, sheet.Options{Orientation: o, Blank: blank})
				b, err := Write(p, "План на день")
				if err != nil {
					t.Fatal(err)
				}
				b2, _ := Write(p, "План на день")
				if !bytes.Equal(b, b2) {
					t.Error("PDF не детерминирован")
				}
				if !bytes.HasPrefix(b, []byte("%PDF-1.4")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) {
					t.Error("заголовок или конец PDF")
				}
				if len(b) > 200<<10 {
					t.Errorf("PDF %d КБ — подмножество шрифта не сработало?", len(b)>>10)
				}
				if out != "" {
					kind := "day"
					if blank {
						kind = "blank"
					}
					name := filepath.Join(out, kind+"-"+map[sheet.Orientation]string{sheet.Portrait: "portrait", sheet.Landscape: "landscape"}[o]+"-"+string(rune('0'+n))+".pdf")
					os.WriteFile(name, b, 0o644)
				}
			}
		}
	}
}
