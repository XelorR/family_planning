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
				t.Errorf("missing rune %q", r)
			}
		}
		if w := f.Width("Мама", 12); w < 20 || w > 40 {
			t.Errorf("width of the Cyrillic sample at 12pt = %.1f", w)
		}
		used := map[uint16]bool{}
		for _, r := range "Привет, Ёжик! Ä" {
			used[f.Glyph(r)] = true
		}
		sub := f.Subset(used)
		if len(sub) > len(src)/4 {
			t.Errorf("subset too large: %d of %d", len(sub), len(src))
		}
		g, err := Parse(sub)
		if err != nil {
			t.Fatalf("subset cannot be parsed: %v", err)
		}
		for r := range map[rune]bool{'П': true, 'Ё': true, 'Ä': true} {
			gid := f.Glyph(r)
			if len(g.glyphData(int(gid))) == 0 {
				t.Errorf("no outline for %q in the subset", r)
			}
			if g.Advance(gid) != f.Advance(gid) {
				t.Errorf("width of %q changed", r)
			}
		}
		if len(g.glyphData(int(f.Glyph('Щ')))) != 0 {
			t.Error("extra glyph in the subset")
		}
		if checksum(sub) != 0xB1B0AFBA {
			t.Errorf("file checksum %x", checksum(sub))
		}
	}
}

func TestBroken(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("not a font at all"), fonts.Regular[:100]} {
		if _, err := Parse(b); err == nil {
			t.Error("error expected")
		}
	}
}
