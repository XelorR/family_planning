// Package pdf writes a printed sheet (sheet.Page) as PDF 1.4.
//
// Fonts are embedded as subsets (only the glyphs in use) as CIDFontType2 with a
// ToUnicode table, so Cyrillic displays and copies the same way in any PDF
// viewer. Icons are vector lines. Output is deterministic: identical data
// gives a byte-for-byte identical PDF on Linux, Windows and Android.
package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"familyplanner/internal/sheet"
	"familyplanner/internal/ttf"
)

type writer struct {
	buf     bytes.Buffer
	offsets []int
}

func (w *writer) obj(body string) int {
	w.offsets = append(w.offsets, w.buf.Len())
	n := len(w.offsets)
	fmt.Fprintf(&w.buf, "%d 0 obj\n%s\nendobj\n", n, body)
	return n
}

// reserve returns the number of an object that will be written later.
func (w *writer) reserve() int {
	w.offsets = append(w.offsets, -1)
	return len(w.offsets)
}

func (w *writer) set(n int, body string) {
	w.offsets[n-1] = w.buf.Len()
	fmt.Fprintf(&w.buf, "%d 0 obj\n%s\nendobj\n", n, body)
}

func (w *writer) stream(n int, dict string, data []byte, compress bool) {
	if compress {
		var z bytes.Buffer
		zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
		zw.Write(data)
		zw.Close()
		data = z.Bytes()
		dict += " /Filter /FlateDecode"
	}
	w.offsets[n-1] = w.buf.Len()
	fmt.Fprintf(&w.buf, "%d 0 obj\n<< %s /Length %d >>\nstream\n", n, dict, len(data))
	w.buf.Write(data)
	w.buf.WriteString("\nendstream\nendobj\n")
}

func num(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "-0" || s == "" {
		return "0"
	}
	return s
}

type fontUse struct {
	f       *ttf.Font
	res     string // F1, F2
	name    string
	glyphs  map[uint16]bool
	unicode map[uint16]rune
}

func (u *fontUse) encode(s string) string {
	var b strings.Builder
	b.WriteByte('<')
	for _, r := range s {
		g := u.f.Glyph(r)
		u.glyphs[g] = true
		if _, ok := u.unicode[g]; !ok && g != 0 {
			u.unicode[g] = r
		}
		fmt.Fprintf(&b, "%04X", g)
	}
	b.WriteByte('>')
	return b.String()
}

// Write builds a PDF from a sheet. title is the document title (file properties).
func Write(p sheet.Page, title string) ([]byte, error) {
	reg, bold, err := sheet.Fonts()
	if err != nil {
		return nil, err
	}
	fonts := []*fontUse{
		{f: reg, res: "F1", name: "DejaVuSans", glyphs: map[uint16]bool{}, unicode: map[uint16]rune{}},
		{f: bold, res: "F2", name: "DejaVuSans-Bold", glyphs: map[uint16]bool{}, unicode: map[uint16]rune{}},
	}
	H := p.H
	var c strings.Builder
	c.WriteString("0 G 0 g 1 J 1 j\n")
	dash := ""
	setDash := func(d []float64) {
		s := "[] 0 d"
		if len(d) > 0 {
			parts := make([]string, len(d))
			for i, v := range d {
				parts[i] = num(v)
			}
			s = "[" + strings.Join(parts, " ") + "] 0 d"
		}
		if s != dash {
			c.WriteString(s + "\n")
			dash = s
		}
	}
	lw := -1.0
	setW := func(v float64) {
		if v != lw {
			c.WriteString(num(v) + " w\n")
			lw = v
		}
	}
	for _, it := range p.Items {
		switch it.Kind {
		case sheet.KLine:
			setW(it.Width)
			setDash(it.Dash)
			fmt.Fprintf(&c, "%s %s m %s %s l S\n", num(it.X0), num(H-it.Y0), num(it.X1), num(H-it.Y1))
		case sheet.KRect:
			x, y, w, h := num(it.X0), num(H-it.Y1), num(it.X1-it.X0), num(it.Y1-it.Y0)
			if it.Fill {
				fmt.Fprintf(&c, "1 g %s %s %s %s re f 0 g\n", x, y, w, h)
			}
			if it.Width > 0 {
				setW(it.Width)
				setDash(it.Dash)
				fmt.Fprintf(&c, "%s %s %s %s re S\n", x, y, w, h)
			}
		case sheet.KPoly:
			if len(it.Pts) < 2 {
				continue
			}
			setW(it.Width)
			setDash(nil)
			for i, pt := range it.Pts {
				op := "l"
				if i == 0 {
					op = "m"
				}
				fmt.Fprintf(&c, "%s %s %s ", num(pt.X), num(H-pt.Y), op)
			}
			if it.Closed {
				c.WriteString("s\n")
			} else {
				c.WriteString("S\n")
			}
		case sheet.KText:
			u := fonts[0]
			if it.Bold {
				u = fonts[1]
			}
			if it.Rot {
				fmt.Fprintf(&c, "BT /%s %s Tf 0 1 -1 0 %s %s Tm %s Tj ET\n", u.res, num(it.Size), num(it.X0), num(H-it.Y0), u.encode(it.Text))
			} else {
				fmt.Fprintf(&c, "BT /%s %s Tf %s %s Td %s Tj ET\n", u.res, num(it.Size), num(it.X0), num(H-it.Y0), u.encode(it.Text))
			}
		}
	}

	w := &writer{}
	w.buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	catalog, pages, page, content, info := w.reserve(), w.reserve(), w.reserve(), w.reserve(), w.reserve()
	var fontRes []string
	for _, u := range fonts {
		if len(u.glyphs) == 0 {
			continue
		}
		ref := writeFont(w, u)
		fontRes = append(fontRes, fmt.Sprintf("/%s %d 0 R", u.res, ref))
	}
	w.set(catalog, fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R /ViewerPreferences << /PrintScaling /None >> >>", pages))
	w.set(pages, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", page))
	w.set(page, fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %s %s] /Resources << /Font << %s >> >> /Contents %d 0 R >>",
		pages, num(p.W), num(p.H), strings.Join(fontRes, " "), content))
	w.stream(content, "", []byte(c.String()), true)
	w.set(info, fmt.Sprintf("<< /Title %s /Producer (Family Planner) >>", textString(title)))

	xref := w.buf.Len()
	fmt.Fprintf(&w.buf, "xref\n0 %d\n0000000000 65535 f \n", len(w.offsets)+1)
	for _, off := range w.offsets {
		fmt.Fprintf(&w.buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&w.buf, "trailer\n<< /Size %d /Root %d 0 R /Info %d 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(w.offsets)+1, catalog, info, xref)
	return w.buf.Bytes(), nil
}

// textString is a PDF string in UTF-16BE with a BOM.
func textString(s string) string {
	var b strings.Builder
	b.WriteString("<FEFF")
	for _, u := range utf16.Encode([]rune(s)) {
		fmt.Fprintf(&b, "%04X", u)
	}
	b.WriteByte('>')
	return b.String()
}

func writeFont(w *writer, u *fontUse) int {
	f := u.f
	scale := 1000 / float64(f.UnitsPerEm)
	gids := make([]int, 0, len(u.glyphs))
	for g := range u.glyphs {
		gids = append(gids, int(g))
	}
	sort.Ints(gids)
	// subset tag: six capital letters derived from the glyph set (deterministic)
	h := fnv.New32a()
	for _, g := range gids {
		fmt.Fprintf(h, "%d,", g)
	}
	sum := h.Sum32()
	tag := make([]byte, 6)
	for i := range tag {
		tag[i] = 'A' + byte(sum%26)
		sum /= 26
	}
	base := string(tag) + "+" + u.name

	type0, cid, desc, file, tounicode := w.reserve(), w.reserve(), w.reserve(), w.reserve(), w.reserve()
	sub := f.Subset(u.glyphs)
	w.stream(file, fmt.Sprintf("/Length1 %d", len(sub)), sub, true)

	var ws strings.Builder
	ws.WriteString("[")
	for _, g := range gids {
		fmt.Fprintf(&ws, " %d [%s]", g, num(float64(f.Advance(uint16(g)))*scale))
	}
	ws.WriteString(" ]")

	w.set(desc, fmt.Sprintf("<< /Type /FontDescriptor /FontName /%s /Flags 32 /FontBBox [%s %s %s %s] /ItalicAngle 0 /Ascent %s /Descent %s /CapHeight %s /StemV 80 /FontFile2 %d 0 R >>",
		base, num(float64(f.BBox[0])*scale), num(float64(f.BBox[1])*scale), num(float64(f.BBox[2])*scale), num(float64(f.BBox[3])*scale),
		num(float64(f.Ascent)*scale), num(float64(f.Descent)*scale), num(float64(f.CapHeight)*scale), file))
	w.set(cid, fmt.Sprintf("<< /Type /Font /Subtype /CIDFontType2 /BaseFont /%s /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor %d 0 R /DW 1000 /W %s /CIDToGIDMap /Identity >>",
		base, desc, ws.String()))

	var cm strings.Builder
	cm.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	var pairs []string
	for _, g := range gids {
		r, ok := u.unicode[uint16(g)]
		if !ok {
			continue
		}
		var hex strings.Builder
		for _, v := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&hex, "%04X", v)
		}
		pairs = append(pairs, fmt.Sprintf("<%04X> <%s>", g, hex.String()))
	}
	for i := 0; i < len(pairs); i += 100 {
		j := i + 100
		if j > len(pairs) {
			j = len(pairs)
		}
		fmt.Fprintf(&cm, "%d beginbfchar\n%s\nendbfchar\n", j-i, strings.Join(pairs[i:j], "\n"))
	}
	cm.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	w.stream(tounicode, "", []byte(cm.String()), true)
	w.set(type0, fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H /DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>",
		base, cid, tounicode))
	return type0
}
