package ttf

import (
	"testing"

	"familyplanner/internal/fonts"
)

func TestDejaVu(t *testing.T) {
	for _, src := range [][]byte{fonts.Regular, fonts.Bold} {
		f, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range "Аа Ёё Яя Zz 0-9 – — → ✓ … · №" {
			if r != ' ' && !f.Has(r) {
				t.Errorf("нет символа %q", r)
			}
		}
		if w := f.Width("Мама", 12); w < 20 || w > 40 {
			t.Errorf("ширина «Мама» 12pt = %.1f", w)
		}
		used := map[uint16]bool{}
		for _, r := range "Привет, Ёжик! Ä" {
			used[f.Glyph(r)] = true
		}
		sub := f.Subset(used)
		if len(sub) > len(src)/4 {
			t.Errorf("подмножество слишком большое: %d из %d", len(sub), len(src))
		}
		g, err := Parse(sub)
		if err != nil {
			t.Fatalf("подмножество не читается: %v", err)
		}
		for r := range map[rune]bool{'П': true, 'Ё': true, 'Ä': true} {
			gid := f.Glyph(r)
			if len(g.glyphData(int(gid))) == 0 {
				t.Errorf("в подмножестве нет контура %q", r)
			}
			if g.Advance(gid) != f.Advance(gid) {
				t.Errorf("ширина %q изменилась", r)
			}
		}
		if len(g.glyphData(int(f.Glyph('Щ')))) != 0 {
			t.Error("лишний глиф в подмножестве")
		}
		if checksum(sub) != 0xB1B0AFBA {
			t.Errorf("контрольная сумма файла %x", checksum(sub))
		}
	}
}

func TestBroken(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("not a font at all"), fonts.Regular[:100]} {
		if _, err := Parse(b); err == nil {
			t.Error("ожидалась ошибка")
		}
	}
}
