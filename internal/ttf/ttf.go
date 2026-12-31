// Package ttf — минимальный разбор TrueType: метрики для вёрстки и подмножество для PDF.
// Без внешних зависимостей; поддерживаются шрифты с контурами glyf (не CFF).
package ttf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
)

type Font struct {
	data       []byte
	tables     map[string][]byte
	UnitsPerEm int
	Ascent     int // hhea, единицы шрифта
	Descent    int // отрицательное
	CapHeight  int
	BBox       [4]int
	ItalicAng  float64
	NumGlyphs  int
	longLoca   bool
	advances   []uint16
	cmap       map[rune]uint16
}

var be = binary.BigEndian

func Parse(data []byte) (*Font, error) {
	f := &Font{data: data, tables: map[string][]byte{}}
	if len(data) < 12 {
		return nil, errors.New("ttf: файл слишком короткий")
	}
	if v := be.Uint32(data); v != 0x00010000 && v != 0x74727565 {
		return nil, errors.New("ttf: нужен TrueType с контурами glyf")
	}
	n := int(be.Uint16(data[4:]))
	if 12+16*n > len(data) {
		return nil, errors.New("ttf: повреждён каталог таблиц")
	}
	for i := 0; i < n; i++ {
		r := data[12+16*i:]
		tag := string(r[:4])
		off, ln := int(be.Uint32(r[8:])), int(be.Uint32(r[12:]))
		if off < 0 || ln < 0 || off+ln > len(data) {
			return nil, fmt.Errorf("ttf: таблица %q за пределами файла", tag)
		}
		f.tables[tag] = data[off : off+ln]
	}
	for _, t := range []string{"head", "hhea", "maxp", "hmtx", "cmap", "loca", "glyf"} {
		if f.tables[t] == nil {
			return nil, fmt.Errorf("ttf: нет таблицы %s", t)
		}
	}
	head := f.tables["head"]
	if len(head) < 54 {
		return nil, errors.New("ttf: короткая таблица head")
	}
	f.UnitsPerEm = int(be.Uint16(head[18:]))
	for i := 0; i < 4; i++ {
		f.BBox[i] = int(int16(be.Uint16(head[36+2*i:])))
	}
	f.longLoca = be.Uint16(head[50:]) == 1
	hhea := f.tables["hhea"]
	if len(hhea) < 36 {
		return nil, errors.New("ttf: короткая таблица hhea")
	}
	f.Ascent = int(int16(be.Uint16(hhea[4:])))
	f.Descent = int(int16(be.Uint16(hhea[6:])))
	nh := int(be.Uint16(hhea[34:]))
	f.NumGlyphs = int(be.Uint16(f.tables["maxp"][4:]))
	hmtx := f.tables["hmtx"]
	if nh == 0 || nh > f.NumGlyphs || len(hmtx) < 4*nh {
		return nil, errors.New("ttf: повреждена таблица hmtx")
	}
	f.advances = make([]uint16, f.NumGlyphs)
	for g := 0; g < f.NumGlyphs; g++ {
		if g < nh {
			f.advances[g] = be.Uint16(hmtx[4*g:])
		} else {
			f.advances[g] = f.advances[nh-1]
		}
	}
	f.CapHeight = f.Ascent * 7 / 10
	if os2 := f.tables["OS/2"]; len(os2) >= 90 && be.Uint16(os2) >= 2 {
		f.CapHeight = int(int16(be.Uint16(os2[88:])))
	}
	if err := f.parseCmap(); err != nil {
		return nil, err
	}
	return f, nil
}

func (f *Font) parseCmap() error {
	t := f.tables["cmap"]
	if len(t) < 4 {
		return errors.New("ttf: короткая таблица cmap")
	}
	n := int(be.Uint16(t[2:]))
	best, bestScore := -1, 0
	for i := 0; i < n && 4+8*i+8 <= len(t); i++ {
		r := t[4+8*i:]
		pid, eid, off := be.Uint16(r), be.Uint16(r[2:]), int(be.Uint32(r[4:]))
		if off+4 > len(t) {
			continue
		}
		format := be.Uint16(t[off:])
		score := 0
		switch {
		case format == 12 && (pid == 3 && eid == 10 || pid == 0):
			score = 3
		case format == 4 && (pid == 3 && eid == 1 || pid == 0):
			score = 2
		}
		if score > bestScore {
			best, bestScore = off, score
		}
	}
	if best < 0 {
		return errors.New("ttf: нет юникодной таблицы cmap")
	}
	f.cmap = map[rune]uint16{}
	s := t[best:]
	switch be.Uint16(s) {
	case 4:
		if len(s) < 14 {
			return errors.New("ttf: повреждён cmap 4")
		}
		segX2 := int(be.Uint16(s[6:]))
		if 16+4*segX2 > len(s) {
			return errors.New("ttf: повреждён cmap 4")
		}
		ends, starts := s[14:], s[16+segX2:]
		deltas, ranges := s[16+2*segX2:], s[16+3*segX2:]
		for i := 0; i < segX2/2; i++ {
			end, start := int(be.Uint16(ends[2*i:])), int(be.Uint16(starts[2*i:]))
			delta, ro := int(be.Uint16(deltas[2*i:])), int(be.Uint16(ranges[2*i:]))
			for c := start; c <= end && c != 0xffff; c++ {
				var g int
				if ro == 0 {
					g = (c + delta) & 0xffff
				} else {
					p := 16 + 3*segX2 + 2*i + ro + 2*(c-start)
					if p+2 > len(s) {
						continue
					}
					g = int(be.Uint16(s[p:]))
					if g != 0 {
						g = (g + delta) & 0xffff
					}
				}
				if g != 0 && g < f.NumGlyphs {
					f.cmap[rune(c)] = uint16(g)
				}
			}
		}
	case 12:
		if len(s) < 16 {
			return errors.New("ttf: повреждён cmap 12")
		}
		ng := int(be.Uint32(s[12:]))
		for i := 0; i < ng && 16+12*i+12 <= len(s); i++ {
			r := s[16+12*i:]
			c0, c1, g := be.Uint32(r), be.Uint32(r[4:]), be.Uint32(r[8:])
			for c := c0; c <= c1 && c-c0 < 0x10000; c++ {
				if gg := g + (c - c0); gg < uint32(f.NumGlyphs) {
					f.cmap[rune(c)] = uint16(gg)
				}
			}
		}
	}
	return nil
}

// Glyph — номер глифа для символа; 0 (.notdef), если символа в шрифте нет.
func (f *Font) Glyph(r rune) uint16 { return f.cmap[r] }

func (f *Font) Has(r rune) bool { _, ok := f.cmap[r]; return ok }

// Advance — ширина глифа в единицах шрифта.
func (f *Font) Advance(g uint16) int {
	if int(g) >= len(f.advances) {
		return 0
	}
	return int(f.advances[g])
}

// Width — ширина строки в пунктах при данном кегле (без кернинга: PDF его тоже не применяет).
func (f *Font) Width(s string, size float64) float64 {
	w := 0
	for _, r := range s {
		w += f.Advance(f.Glyph(r))
	}
	return float64(w) * size / float64(f.UnitsPerEm)
}

func (f *Font) glyphData(g int) []byte {
	loca, glyf := f.tables["loca"], f.tables["glyf"]
	var a, b int
	if f.longLoca {
		if 4*g+8 > len(loca) {
			return nil
		}
		a, b = int(be.Uint32(loca[4*g:])), int(be.Uint32(loca[4*g+4:]))
	} else {
		if 2*g+4 > len(loca) {
			return nil
		}
		a, b = 2*int(be.Uint16(loca[2*g:])), 2*int(be.Uint16(loca[2*g+2:]))
	}
	if a >= b || b > len(glyf) {
		return nil
	}
	return glyf[a:b]
}

// components — глифы, на которые ссылается составной глиф.
func components(d []byte) []int {
	if len(d) < 10 || int16(be.Uint16(d)) >= 0 {
		return nil
	}
	var out []int
	p := 10
	for p+4 <= len(d) {
		flags := be.Uint16(d[p:])
		out = append(out, int(be.Uint16(d[p+2:])))
		p += 4
		if flags&0x0001 != 0 {
			p += 4
		} else {
			p += 2
		}
		switch {
		case flags&0x0008 != 0:
			p += 2
		case flags&0x0040 != 0:
			p += 4
		case flags&0x0080 != 0:
			p += 8
		}
		if flags&0x0020 == 0 {
			break
		}
	}
	return out
}

// Subset — копия шрифта, где контуры есть только у нужных глифов (и их компонентов).
// Номера глифов не меняются, поэтому в PDF можно использовать CIDToGIDMap /Identity.
// Таблицы раскладки (GSUB/GPOS/kern/MATH) и имена отбрасываются.
func (f *Font) Subset(used map[uint16]bool) []byte {
	keep := map[int]bool{0: true}
	var stack []int
	for g := range used {
		stack = append(stack, int(g))
	}
	for len(stack) > 0 {
		g := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if keep[g] || g >= f.NumGlyphs {
			continue
		}
		keep[g] = true
		stack = append(stack, components(f.glyphData(g))...)
	}
	if !keep[0] {
		keep[0] = true
	}
	for _, c := range components(f.glyphData(0)) {
		keep[c] = true
	}

	var glyf []byte
	loca := make([]byte, 4*(f.NumGlyphs+1))
	for g := 0; g < f.NumGlyphs; g++ {
		be.PutUint32(loca[4*g:], uint32(len(glyf)))
		if keep[g] {
			glyf = append(glyf, f.glyphData(g)...)
			for len(glyf)%4 != 0 {
				glyf = append(glyf, 0)
			}
		}
	}
	be.PutUint32(loca[4*f.NumGlyphs:], uint32(len(glyf)))

	head := append([]byte(nil), f.tables["head"]...)
	be.PutUint32(head[8:], 0)  // checkSumAdjustment — пересчитаем
	be.PutUint16(head[50:], 1) // длинная loca

	out := map[string][]byte{"head": head, "loca": loca, "glyf": glyf}
	for _, t := range []string{"hhea", "maxp", "hmtx", "cvt ", "fpgm", "prep", "OS/2", "post", "cmap"} {
		if b := f.tables[t]; b != nil {
			out[t] = b
		}
	}
	if p := out["post"]; len(p) >= 32 {
		// post формата 3 — без имён глифов: меньше и достаточно для PDF.
		np := append([]byte(nil), p[:32]...)
		be.PutUint32(np, 0x00030000)
		out["post"] = np
	}
	return assemble(out)
}

func checksum(b []byte) uint32 {
	var s uint32
	for i := 0; i < len(b); i += 4 {
		var w [4]byte
		copy(w[:], b[i:])
		s += be.Uint32(w[:])
	}
	return s
}

func assemble(tables map[string][]byte) []byte {
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	n := len(tags)
	es, sr := 0, 1
	for sr*2 <= n {
		sr *= 2
		es++
	}
	hdr := make([]byte, 12+16*n)
	be.PutUint32(hdr, 0x00010000)
	be.PutUint16(hdr[4:], uint16(n))
	be.PutUint16(hdr[6:], uint16(sr*16))
	be.PutUint16(hdr[8:], uint16(es))
	be.PutUint16(hdr[10:], uint16(n*16-sr*16))
	body := []byte{}
	headOff := 0
	for i, t := range tags {
		b := tables[t]
		off := len(hdr) + len(body)
		if t == "head" {
			headOff = off
		}
		r := hdr[12+16*i:]
		copy(r, t)
		be.PutUint32(r[4:], checksum(b))
		be.PutUint32(r[8:], uint32(off))
		be.PutUint32(r[12:], uint32(len(b)))
		body = append(body, b...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	all := append(hdr, body...)
	be.PutUint32(all[headOff+8:], 0xB1B0AFBA-checksum(all))
	return all
}
