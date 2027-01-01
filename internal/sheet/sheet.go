// Package sheet lays out the printed A4 sheet for a single day.
//
// The result is a list of simple primitives in points (1/72 inch, origin at the
// top left): lines, rectangles, polylines and text lines with line breaks already
// computed. Both the PDF (package pdf) and the on-screen preview are built from it,
// so what you see in the preview is exactly what gets printed.
//
// Sheet rules: exactly one page; only black lines and text on white;
// large type; a checkbox for every event; space for notes.
// If a label does not fit in its block it is never clipped: the block gets a number
// and the full text goes to a footnote at the bottom of the sheet.
package sheet

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"

	"familyplanner/internal/fonts"
	"familyplanner/internal/grid"
	"familyplanner/internal/i18n"
	"familyplanner/internal/icons"
	"familyplanner/internal/model"
	"familyplanner/internal/ttf"
)

// A4 size in points.
const (
	A4W = 595.28
	A4H = 841.89
	mm  = 72 / 25.4
)

type Orientation uint8

const (
	Portrait  Orientation = iota // members in columns, time top to bottom
	Landscape                    // members in rows, time left to right
)

func (o Orientation) String() string {
	if o == Landscape {
		return i18n.T("landscape")
	}
	return i18n.T("portrait")
}

type Options struct {
	Orientation Orientation
	Blank       bool // "Blank template": the grid with members, no events
}

type Kind uint8

const (
	KLine Kind = iota
	KRect
	KPoly
	KText
)

type Pt struct{ X, Y float64 }

// Item is a single primitive. The color is always black; Fill on a rectangle is a white fill
// that only hides the grid lines under an event block.
type Item struct {
	Kind   Kind
	X0, Y0 float64 // line: start; rectangle: top left; text: baseline start
	X1, Y1 float64 // line: end; rectangle: bottom right
	Width  float64 // line width
	Dash   []float64
	Fill   bool
	Pts    []Pt
	Closed bool
	Text   string
	Size   float64
	Bold   bool
	Rot    bool // text rotated 90° counterclockwise: the line runs bottom to top
}

type Page struct {
	W, H  float64
	Items []Item
	// for checks and messages
	Footnotes int // how many events got a number and a footnote
	Lost      int // how many footnotes did not fit (the sheet says so explicitly)
}

var (
	fontOnce      sync.Once
	regular, bold *ttf.Font
	fontErr       error
)

// Fonts returns the sheet fonts (the PDF uses the same objects).
func Fonts() (reg, b *ttf.Font, err error) {
	fontOnce.Do(func() {
		if regular, fontErr = ttf.Parse(fonts.Regular); fontErr == nil {
			bold, fontErr = ttf.Parse(fonts.Bold)
		}
	})
	return regular, bold, fontErr
}

func font(b bool) *ttf.Font {
	if b {
		return bold
	}
	return regular
}

func width(s string, size float64, b bool) float64 { return font(b).Width(s, size) }

// Ascent is the fraction of the font size above the baseline (for the preview).
func Ascent(b bool) float64 {
	f := font(b)
	return float64(f.Ascent) / float64(f.UnitsPerEm)
}

// ---------------------------------------------------------------- building

type builder struct {
	page Page
}

func (b *builder) line(x0, y0, x1, y1, w float64, dash ...float64) {
	b.page.Items = append(b.page.Items, Item{Kind: KLine, X0: x0, Y0: y0, X1: x1, Y1: y1, Width: w, Dash: dash})
}

func (b *builder) rect(x0, y0, x1, y1, w float64, fill bool, dash ...float64) {
	b.page.Items = append(b.page.Items, Item{Kind: KRect, X0: x0, Y0: y0, X1: x1, Y1: y1, Width: w, Fill: fill, Dash: dash})
}

func (b *builder) text(x, y float64, s string, size float64, bo bool) {
	if s == "" {
		return
	}
	b.page.Items = append(b.page.Items, Item{Kind: KText, X0: x, Y0: y, Text: s, Size: size, Bold: bo})
}

// geom is the sheet grid: time axis t and people axis p.
type geom struct {
	land           bool
	start, end     int     // minutes
	x0, y0, x1, y1 float64 // grid area
	n              int
}

func (g geom) slotLen() float64 { // points per minute
	if g.land {
		return (g.x1 - g.x0) / float64(g.end-g.start)
	}
	return (g.y1 - g.y0) / float64(g.end-g.start)
}

func (g geom) laneLen() float64 {
	if g.land {
		return (g.y1 - g.y0) / float64(g.n)
	}
	return (g.x1 - g.x0) / float64(g.n)
}

func (g geom) tpos(m int) float64 {
	if g.land {
		return g.x0 + float64(m-g.start)*g.slotLen()
	}
	return g.y0 + float64(m-g.start)*g.slotLen()
}

func (g geom) ppos(p float64) float64 {
	if g.land {
		return g.y0 + p*g.laneLen()
	}
	return g.x0 + p*g.laneLen()
}

// rect for time [t0,t1) and a fraction of the people axis [p0,p1) (in columns).
func (g geom) rect(t0, t1 int, p0, p1 float64) (x0, y0, x1, y1 float64) {
	a0, a1, b0, b1 := g.tpos(t0), g.tpos(t1), g.ppos(p0), g.ppos(p1)
	if g.land {
		return a0, b0, a1, b1
	}
	return b0, a0, b1, a1
}

// Build lays out the sheet. cols are the present members in the day's column order.
func Build(d model.Day, fam model.Family, s grid.Settings, cols []model.PersonID, o Options) Page {
	if _, _, err := Fonts(); err != nil {
		panic("embedded font is corrupt: " + err.Error()) // a build error, not a data error
	}
	if o.Blank {
		d.Events = nil
	}
	// Only present members are shown.
	pres := model.Day{Date: d.Date, People: cols, Events: d.Events}

	b := &builder{}
	W, H := A4W, A4H
	if o.Orientation == Landscape {
		W, H = A4H, A4W
	}
	b.page.W, b.page.H = W, H
	M := 10 * mm

	// Header: weekday and date.
	title := model.HeaderDate(d.Date)
	ts := fitSize(title, W-2*M, 20, 12, true)
	b.text(M, M+ts*0.8, title, ts, true)
	top := M + ts*0.8 + 12

	if len(cols) == 0 {
		b.text(M, top+20, i18n.T("Nobody is marked as a member on this day."), 12, false)
		notes(b, M, top+40, W-M, H-M)
		return b.page
	}

	start, end := grid.Range(s, pres)
	land := o.Orientation == Landscape
	notesH := 74.0
	if land {
		notesH = 52
	}

	// Member labels: one font size for all, up to two lines.
	names := make([]string, len(cols))
	for i, id := range cols {
		names[i] = fam.Name(id)
	}

	// Footnotes affect the grid height, and the grid size affects what needs footnotes.
	// Repeat until the footnote height stops growing (usually 1–2 passes).
	fnH := 0.0
	var res *layoutResult
	for iter := 0; iter < 6; iter++ {
		res = layoutGrid(pres, fam, cols, names, start, end, land, s.Clock24, M, top, W, H-M-notesH-fnH)
		need := footnoteHeight(res.notes, W-2*M, maxFootH(H, top, M, notesH))
		if need <= fnH+0.01 {
			break
		}
		fnH = need
	}
	res.emit(b)
	y := res.gridBottom + 8
	used, lost := drawFootnotes(b, res.notes, M, y, W-M, maxFootH(H, top, M, notesH))
	b.page.Footnotes, b.page.Lost = len(res.notes), lost
	notes(b, M, math.Max(y+used, H-M-notesH), W-M, H-M)
	return b.page
}

func maxFootH(H, top, M, notesH float64) float64 { return (H - top - M - notesH) * 0.33 }

// notes is the space for handwritten notes: a caption and ruled lines.
func notes(b *builder, x0, y0, x1, y1 float64) {
	if y1-y0 < 24 {
		return
	}
	b.text(x0, y0+12, i18n.T("Notes"), 10, true)
	for y := y0 + 34; y <= y1+0.01; y += 20 {
		b.line(x0, y, x1, y, 0.4)
	}
}

// fitSize is the largest font size from max down to min (step 0.5) at which the line fits.
func fitSize(s string, w, max, min float64, bo bool) float64 {
	for sz := max; sz > min; sz -= 0.5 {
		if width(s, sz, bo) <= w {
			return sz
		}
	}
	return min
}

// wrap wraps text by words. ok=false if some word is wider than the line.
// first is the width of the first line (may be smaller because of the checkbox and icon).
func wrap(s string, first, rest, size float64, bo bool) (lines []string, ok bool) {
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil, true
	}
	w := first
	cur := ""
	for _, wd := range words {
		cand := wd
		if cur != "" {
			cand = cur + " " + wd
		}
		if width(cand, size, bo) <= w {
			cur = cand
			continue
		}
		if cur == "" { // the whole word does not fit
			if len(lines) == 0 && w < rest && width(wd, size, bo) <= rest {
				lines, w = append(lines, ""), rest // the first line is left to the checkbox and icon
				cur = wd
				continue
			}
			return nil, false
		}
		lines = append(lines, cur)
		w = rest
		if width(wd, size, bo) > w {
			return nil, false
		}
		cur = wd
	}
	return append(lines, cur), true
}

// ---------------------------------------------------------------- grid and events

type block struct {
	ev     int
	t0, t1 int
	p0, p1 float64 // in columns, lanes included
	x0, y0 float64
	x1, y1 float64
}

type layoutResult struct {
	h24        bool
	g          geom
	d          model.Day
	fam        model.Family
	cols       []model.PersonID
	names      []string
	nameSize   float64
	gutter     float64
	headH      float64
	blocks     []block
	numbers    map[int]int // event → footnote number
	notes      []footnote
	gridBottom float64
}

type footnote struct {
	n    int
	text string
}

func layoutGrid(d model.Day, fam model.Family, cols []model.PersonID, names []string, start, end int,
	land, h24 bool, M, top, W, bottom float64) *layoutResult {
	r := &layoutResult{d: d, fam: fam, cols: cols, names: names, h24: h24}
	n := len(cols)
	if land {
		// Names on the left (up to two lines), hours on top.
		r.nameSize = 12
		maxW := 0.0
		for _, s := range names {
			maxW = math.Max(maxW, width(s, r.nameSize, true))
		}
		r.gutter = math.Min(math.Max(maxW+10, 54), 110)
		r.headH = 16
		r.g = geom{land: true, start: start, end: end, x0: M + r.gutter, y0: top + r.headH, x1: W - M, y1: bottom - 8, n: n}
		lane := r.g.laneLen()
		for r.nameSize > 6 && !namesFit(names, r.gutter-8, lane-4, r.nameSize) {
			r.nameSize -= 0.5
		}
	} else {
		r.gutter = 34
		r.g = geom{start: start, end: end, x0: M + r.gutter, x1: W - M, n: n}
		lane := r.g.laneLen()
		r.nameSize = 13
		for r.nameSize > 6 && !namesFit(names, lane-6, 2*r.nameSize*1.15, r.nameSize) {
			r.nameSize -= 0.5
		}
		lines := 1
		for _, s := range names {
			if l, _ := wrap(s, lane-6, lane-6, r.nameSize, true); len(l) > lines {
				lines = len(l)
			}
		}
		r.headH = float64(lines)*r.nameSize*1.15 + 8
		r.g.y0, r.g.y1 = top+r.headH, bottom-8
	}
	r.gridBottom = r.g.y1
	r.placeEvents()
	return r
}

func namesFit(names []string, w, h, size float64) bool {
	for _, s := range names {
		l, ok := wrap(s, w, w, size, true)
		if !ok || len(l) > 2 || float64(len(l))*size*1.15 > h {
			return false
		}
	}
	return true
}

type unit struct {
	ev, col     int
	s, e        int // with travel time, for lanes
	lane, lanes int
}

// placeEvents distributes events across columns. Events overlapping for one member
// split the column into lanes; adjacent columns of one event without overlaps
// merge into a single shared block.
func (r *layoutResult) placeEvents() {
	d := r.d
	idx := grid.ColIndex(r.cols)
	perCol := make([][]*unit, len(r.cols))
	for ei, e := range d.Events {
		for _, p := range e.People {
			c, ok := idx[p]
			if !ok {
				continue
			}
			u := &unit{ev: ei, col: c, s: e.Start - e.TravelBefore, e: e.End + e.TravelAfter}
			perCol[c] = append(perCol[c], u)
		}
	}
	units := map[[2]int]*unit{}
	for c, us := range perCol {
		sort.SliceStable(us, func(i, j int) bool {
			if us[i].s != us[j].s {
				return us[i].s < us[j].s
			}
			return us[i].e-us[i].s > us[j].e-us[j].s
		})
		// greedy interval coloring within overlap clusters
		for i := 0; i < len(us); {
			j, clEnd := i, us[i].e
			var laneEnd []int
			for ; j < len(us) && (j == i || us[j].s < clEnd); j++ {
				u := us[j]
				l := 0
				for l < len(laneEnd) && laneEnd[l] > u.s {
					l++
				}
				if l == len(laneEnd) {
					laneEnd = append(laneEnd, 0)
				}
				laneEnd[l], u.lane = u.e, l
				if u.e > clEnd {
					clEnd = u.e
				}
			}
			for k := i; k < j; k++ {
				us[k].lanes = len(laneEnd)
			}
			i = j
		}
		for _, u := range us {
			units[[2]int{u.ev, c}] = u
		}
	}
	// blocks: adjacent columns of an event merge if neither has overlaps
	for ei, e := range d.Events {
		var cs []int
		for _, p := range e.People {
			if c, ok := idx[p]; ok {
				cs = append(cs, c)
			}
		}
		sort.Ints(cs)
		for i := 0; i < len(cs); {
			u := units[[2]int{ei, cs[i]}]
			j := i + 1
			if u.lanes == 1 {
				for j < len(cs) && cs[j] == cs[j-1]+1 && units[[2]int{ei, cs[j]}].lanes == 1 {
					j++
				}
			}
			last := units[[2]int{ei, cs[j-1]}]
			p0 := float64(cs[i]) + float64(u.lane)/float64(u.lanes)
			p1 := float64(cs[j-1]) + float64(last.lane+1)/float64(last.lanes)
			r.blocks = append(r.blocks, block{ev: ei, t0: e.Start, t1: e.End, p0: p0, p1: p1})
			i = j
		}
	}
	for i := range r.blocks {
		bl := &r.blocks[i]
		bl.x0, bl.y0, bl.x1, bl.y1 = r.g.rect(bl.t0, bl.t1, bl.p0, bl.p1)
		in := 1.2
		if bl.x1-bl.x0 < 14 || bl.y1-bl.y0 < 14 {
			in = 0.6 // a short event: every point of height counts
		}
		bl.x0, bl.y0, bl.x1, bl.y1 = bl.x0+in, bl.y0+in, bl.x1-in, bl.y1-in
	}
	// Events that do not fit entirely get a number and a footnote.
	need := map[int]bool{}
	for _, bl := range r.blocks {
		if _, ok := r.fit(bl, 0); !ok {
			need[bl.ev] = true
		}
	}
	var evs []int
	for ev := range need {
		evs = append(evs, ev)
	}
	sort.Slice(evs, func(i, j int) bool {
		a, b := d.Events[evs[i]], d.Events[evs[j]]
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		return firstCol(a, idx) < firstCol(b, idx)
	})
	r.numbers = map[int]int{}
	r.notes = nil
	for i, ev := range evs {
		r.numbers[ev] = i + 1
		r.notes = append(r.notes, footnote{n: i + 1, text: r.describe(d.Events[ev])})
	}
}

func firstCol(e model.Event, idx map[model.PersonID]int) int {
	m := 1 << 30
	for _, p := range e.People {
		if c, ok := idx[p]; ok && c < m {
			m = c
		}
	}
	return m
}

// describe returns the full event label for a footnote.
func (r *layoutResult) describe(e model.Event) string {
	parts := []string{model.FormatRange(e.Start, e.End, r.h24) + " " + strings.TrimSpace(e.Title)}
	var who []string
	for _, p := range e.People {
		if r.d.Present(p) {
			who = append(who, r.fam.Name(p))
		}
	}
	if len(who) > 0 {
		parts = append(parts, strings.Join(who, ", "))
	}
	if h := helpText(e, r.fam); h != "" {
		parts = append(parts, h)
	}
	if e.TravelBefore > 0 || e.TravelAfter > 0 {
		var t []string
		if e.TravelBefore > 0 {
			t = append(t, i18n.F("%d min before", e.TravelBefore))
		}
		if e.TravelAfter > 0 {
			t = append(t, i18n.F("%d min after", e.TravelAfter))
		}
		parts = append(parts, i18n.T("travel")+" "+strings.Join(t, ", "))
	}
	if n := strings.TrimSpace(e.Note); n != "" {
		parts = append(parts, n)
	}
	return strings.Join(parts, " · ")
}

func helpText(e model.Event, fam model.Family) string {
	if e.Help == nil || e.Help.From == "" || e.Help.To == "" {
		return ""
	}
	return fam.Name(e.Help.From) + " → " + fam.Name(e.Help.To)
}

// ---------------------------------------------------------------- label in a block

const (
	cbSize = 7.0
	lineK  = 1.18
	capK   = 0.76 // cap height (with margin) as a fraction of the font size
	descK  = 0.22 // descender depth (p, y, g)
)

type placed struct {
	x, y float64 // baseline start (in the block's local coordinates)
	s    string
	size float64
	bold bool
}

// label is a label in the block's local coordinates: x along the line, y down the lines.
// For a rotated label (narrow tall block) the line runs bottom to top.
type label struct {
	cb     [4]float64
	hasCB  bool
	ic     *icons.Icon
	icX    float64
	icY    float64
	icSize float64
	texts  []placed
	rot    bool
}

type content struct {
	title   string
	details []string
	ic      *icons.Icon
}

func (r *layoutResult) content(ev int) content {
	e := r.d.Events[ev]
	c := content{title: strings.TrimSpace(e.Title), ic: icons.Get(e.Icon)}
	if c.title == "" {
		c.title = i18n.T("Untitled")
	}
	if h := helpText(e, r.fam); h != "" {
		c.details = append(c.details, h)
	}
	if n := strings.TrimSpace(e.Note); n != "" {
		c.details = append(c.details, n)
	}
	return c
}

// mode is what to show in a block.
type mode uint8

const (
	mFull      mode = iota // title (with icon) and details
	mTitle                 // number, title (icon if it fits)
	mTitleBare             // number and title without icon
	mNumber                // number only
)

// layoutLabel lays out a label in a w×h box. ok=false if it does not fit.
func layoutLabel(w, h float64, c content, num int, size float64, m mode) (label, bool) {
	pad := 2.5
	if h < 16 || w < 16 {
		pad = 1
	}
	if m == mNumber && h < 12 {
		pad = 0.6
	}
	var lb label
	cb := math.Min(cbSize, size*0.62)
	indent := cb + 3
	lb.hasCB = true
	lb.cb = [4]float64{pad, pad + size*capK/2 - cb/2 + 0.3, pad + cb, pad + size*capK/2 + cb/2 + 0.3}
	if c.ic != nil && (m == mFull || m == mTitle) {
		lb.ic, lb.icSize = c.ic, size*0.85
		lb.icX, lb.icY = pad+indent, pad+size*capK/2-lb.icSize/2
		indent += lb.icSize + 3
	}
	prefix := ""
	if num > 0 {
		prefix = fmt.Sprintf("%d.", num)
	}
	y := pad + size*capK
	bottom := y + descK*size
	if m == mNumber {
		if width(prefix, size, true) > w-pad-indent {
			return lb, false
		}
		lb.texts = []placed{{pad + indent, y, prefix, size, true}}
		bottom = y + 0.02*size // digits have no descenders
	} else {
		t := c.title
		if prefix != "" {
			t = prefix + " " + t
		}
		ls, ok := wrap(t, w-pad-indent, w-2*pad, size, true)
		if !ok {
			return lb, false
		}
		for i, s := range ls {
			x := pad
			if i == 0 {
				x += indent
			}
			lb.texts = append(lb.texts, placed{x, y, s, size, true})
			bottom = y + descK*size
			y += size * lineK
		}
		if m == mFull && len(c.details) > 0 {
			ds := math.Max(size-2, 8)
			y = bottom + size*0.2 + ds*capK
			for _, dt := range c.details {
				dl, ok := wrap(dt, w-2*pad, w-2*pad, ds, false)
				if !ok {
					return lb, false
				}
				for _, s := range dl {
					lb.texts = append(lb.texts, placed{pad, y, s, ds, false})
					bottom = y + descK*ds
					y += ds * lineK
				}
			}
		}
	}
	if bottom > h-pad*0.6+0.01 {
		return lb, false
	}
	return lb, true
}

var titleSizes = []float64{12, 10.5, 9}

// fit picks the block label. num=0: everything is required (title and details), otherwise ok=false.
// num>0: the footnote number comes first; less may be shown, the full text goes to the footnote.
// In a narrow tall block (landscape sheet, short events) the label is rotated.
func (r *layoutResult) fit(bl block, num int) (label, bool) {
	c := r.content(bl.ev)
	w, h := bl.x1-bl.x0, bl.y1-bl.y0
	frames := []bool{false}
	if h > w*1.3 {
		frames = append(frames, true)
	}
	attempt := func(m mode, sizes []float64) (label, bool) {
		for _, sz := range sizes {
			for _, rot := range frames {
				fw, fh := w, h
				if rot {
					fw, fh = h, w
				}
				if lb, ok := layoutLabel(fw, fh, c, num, sz, m); ok {
					lb.rot = rot
					return lb, true
				}
			}
		}
		return label{}, false
	}
	if lb, ok := attempt(mFull, titleSizes); ok || num == 0 {
		return lb, ok
	}
	for _, m := range []mode{mTitle, mTitleBare} {
		if lb, ok := attempt(m, titleSizes); ok {
			return lb, true
		}
	}
	var small []float64
	for sz := 11.0; sz >= 5; sz -= 0.5 {
		small = append(small, sz)
	}
	if lb, ok := attempt(mNumber, small); ok {
		return lb, true
	}
	// a tiny block: place the number anyway, even if it overflows
	return label{texts: []placed{{1, h/2 + 2, fmt.Sprintf("%d.", num), 5, true}}}, true
}

// place converts a label from the block's local coordinates to sheet coordinates.
func (b *builder) place(bl block, lb label) {
	pt := func(x, y float64) (float64, float64) {
		if lb.rot { // the local x axis runs up from the bottom-left corner
			return bl.x0 + y, bl.y1 - x
		}
		return bl.x0 + x, bl.y0 + y
	}
	if lb.hasCB {
		x0, y0 := pt(lb.cb[0], lb.cb[1])
		x1, y1 := pt(lb.cb[2], lb.cb[3])
		b.rect(math.Min(x0, x1), math.Min(y0, y1), math.Max(x0, x1), math.Max(y0, y1), 0.7, false)
	}
	if lb.ic != nil {
		for i, l := range lb.ic.Lines {
			pts := make([]Pt, len(l))
			for j, q := range l {
				x, y := pt(lb.icX+q.X*lb.icSize, lb.icY+q.Y*lb.icSize)
				pts[j] = Pt{x, y}
			}
			b.page.Items = append(b.page.Items, Item{Kind: KPoly, Pts: pts, Closed: lb.ic.Closed[i], Width: 0.6})
		}
	}
	for _, t := range lb.texts {
		if t.s == "" {
			continue
		}
		x, y := pt(t.x, t.y)
		b.page.Items = append(b.page.Items, Item{Kind: KText, X0: x, Y0: y, Text: t.s, Size: t.size, Bold: t.bold, Rot: lb.rot})
	}
}

// ---------------------------------------------------------------- output

func (r *layoutResult) emit(b *builder) {
	g := r.g
	// hours
	step := 60
	if g.slotLen()*60 < 26 && !g.land || g.slotLen()*60 < 28 && g.land {
		step = 120
	}
	for m := (g.start + 59) / 60 * 60; m <= g.end; m += 60 {
		t := g.tpos(m)
		if (m-g.start)%step != 0 && m != g.end {
			continue
		}
		s := model.FormatHour(m, r.h24)
		if g.land {
			w := width(s, 9, false)
			x := t - w/2
			x = math.Max(x, g.x0-w/2)
			x = math.Min(x, g.x1-w+w/2)
			b.text(x, g.y0-5, s, 9, false)
		} else {
			w := width(s, 9, false)
			b.text(g.x0-4-w, t+3.2, s, 9, false)
		}
	}
	// time lines: hour is solid, half hour is dashed
	for m := g.start + 30; m < g.end; m += 30 {
		t := g.tpos(m)
		if m%60 == 0 {
			if g.land {
				b.line(t, g.y0, t, g.y1, 0.5)
			} else {
				b.line(g.x0, t, g.x1, t, 0.5)
			}
		} else {
			if g.land {
				b.line(t, g.y0, t, g.y1, 0.3, 1, 2)
			} else {
				b.line(g.x0, t, g.x1, t, 0.3, 1, 2)
			}
		}
	}
	// member separators and labels
	for i := 0; i < g.n; i++ {
		p0, p1 := g.ppos(float64(i)), g.ppos(float64(i+1))
		if i > 0 {
			if g.land {
				b.line(g.x0-r.gutter+2, p0, g.x1, p0, 0.6)
			} else {
				b.line(p0, g.y0-r.headH+2, p0, g.y1, 0.6)
			}
		}
		if g.land {
			ls, _ := wrap(r.names[i], r.gutter-8, r.gutter-8, r.nameSize, true)
			lh := r.nameSize * 1.15
			y := (p0+p1)/2 - float64(len(ls))*lh/2 + r.nameSize*0.85
			for _, s := range ls {
				b.text(g.x0-r.gutter+4, y, s, r.nameSize, true)
				y += lh
			}
		} else {
			ls, _ := wrap(r.names[i], p1-p0-6, p1-p0-6, r.nameSize, true)
			lh := r.nameSize * 1.15
			y := g.y0 - r.headH + 4 + r.nameSize*0.85 + (r.headH-8-float64(len(ls))*lh)/2
			for _, s := range ls {
				b.text((p0+p1)/2-width(s, r.nameSize, true)/2, y, s, r.nameSize, true)
				y += lh
			}
		}
	}
	b.rect(g.x0, g.y0, g.x1, g.y1, 0.8, false)
	if g.land {
		b.line(g.x0-r.gutter+2, g.y0, g.x0, g.y0, 0.8)
		b.line(g.x0-r.gutter+2, g.y1, g.x0, g.y1, 0.8)
	} else {
		b.line(g.x0, g.y0-r.headH+2, g.x0, g.y0, 0.8)
		b.line(g.x1, g.y0-r.headH+2, g.x1, g.y0, 0.8)
	}

	// travel time: dashed frames before and after the block
	for _, bl := range r.blocks {
		e := r.d.Events[bl.ev]
		if e.TravelBefore > 0 {
			x0, y0, x1, y1 := g.rect(e.Start-e.TravelBefore, e.Start, bl.p0, bl.p1)
			b.rect(x0+3, y0+1, x1-3, y1-1, 0.5, false, 2, 1.5)
		}
		if e.TravelAfter > 0 {
			x0, y0, x1, y1 := g.rect(e.End, e.End+e.TravelAfter, bl.p0, bl.p1)
			b.rect(x0+3, y0+1, x1-3, y1-1, 0.5, false, 2, 1.5)
		}
	}
	// link between non-adjacent parts of one event: a dashed line between them (under the blocks)
	byEv := map[int][]block{}
	for _, bl := range r.blocks {
		byEv[bl.ev] = append(byEv[bl.ev], bl)
	}
	for _, bls := range byEv {
		for i := 0; i+1 < len(bls); i++ {
			a, c := bls[i], bls[i+1]
			if g.land {
				x := (math.Max(a.x0, c.x0) + math.Min(a.x1, c.x1)) / 2
				b.line(x, a.y1, x, c.y0, 0.9, 3, 2)
			} else {
				y := (math.Max(a.y0, c.y0) + math.Min(a.y1, c.y1)) / 2
				b.line(a.x1, y, c.x0, y, 0.9, 3, 2)
			}
		}
	}
	// event blocks
	for _, bl := range r.blocks {
		b.rect(bl.x0, bl.y0, bl.x1, bl.y1, 1, true)
		lb, _ := r.fit(bl, r.numbers[bl.ev])
		b.place(bl, lb)
	}
}

// ---------------------------------------------------------------- footnotes

type fnLayout struct {
	size  float64
	cols  int
	lines [][]string // per footnote
	h     float64
}

func layoutNotes(ns []footnote, w float64, size float64, cols int) fnLayout {
	l := fnLayout{size: size, cols: cols}
	colW := (w - float64(cols-1)*12) / float64(cols)
	lh := size * 1.2
	heights := make([]float64, len(ns))
	for i, n := range ns {
		ind := width("00.", size, true) + 3
		ls, ok := wrap(n.text, colW-ind, colW-ind, size, false)
		if !ok { // a very long word: break by characters, but without losing text
			ls = hardWrap(n.text, colW-ind, size)
		}
		l.lines = append(l.lines, ls)
		heights[i] = float64(len(ls)) * lh
	}
	// columns fill top to bottom; the height is the tallest column
	per := (len(ns) + cols - 1) / cols
	for c := 0; c < cols; c++ {
		h := 0.0
		for i := c * per; i < (c+1)*per && i < len(ns); i++ {
			h += heights[i]
		}
		l.h = math.Max(l.h, h)
	}
	return l
}

// hardWrap breaks words longer than the line by characters (links and the like).
func hardWrap(s string, w, size float64) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if width(cur+string(r), size, false) > w && cur != "" {
			out = append(out, cur)
			cur = ""
			if r == ' ' {
				continue
			}
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

var noteVariants = []struct {
	size float64
	cols int
}{{10, 1}, {9, 1}, {9, 2}, {8, 2}, {7, 2}, {7, 3}, {6, 3}}

func chooseNotes(ns []footnote, w, maxH float64) fnLayout {
	var l fnLayout
	for _, v := range noteVariants {
		l = layoutNotes(ns, w, v.size, v.cols)
		if l.h <= maxH {
			return l
		}
	}
	return l
}

func footnoteHeight(ns []footnote, w, maxH float64) float64 {
	if len(ns) == 0 {
		return 0
	}
	return math.Min(chooseNotes(ns, w, maxH).h, maxH) + 10
}

// drawFootnotes returns the height used and the number of footnotes that did not fit
// (the sheet says so explicitly instead of dropping them silently).
func drawFootnotes(b *builder, ns []footnote, x0, y0, x1, maxH float64) (float64, int) {
	if len(ns) == 0 {
		return 0, 0
	}
	l := chooseNotes(ns, x1-x0, maxH)
	lh := l.size * 1.2
	colW := (x1 - x0 - float64(l.cols-1)*12) / float64(l.cols)
	per := (len(ns) + l.cols - 1) / l.cols
	ind := width("00.", l.size, true) + 3
	limit := y0 + maxH
	lost := 0
	reserve := 0.0
	if l.h > maxH {
		reserve = lh // the "did not fit" line
	}
	maxY := y0
	for c := 0; c < l.cols; c++ {
		x := x0 + float64(c)*(colW+12)
		y := y0 + l.size
		for i := c * per; i < (c+1)*per && i < len(ns); i++ {
			if y+float64(len(l.lines[i])-1)*lh > limit-reserve {
				lost++
				continue
			}
			b.text(x, y, fmt.Sprintf("%d.", ns[i].n), l.size, true)
			for _, s := range l.lines[i] {
				b.text(x+ind, y, s, l.size, false)
				y += lh
			}
		}
		maxY = math.Max(maxY, y)
	}
	if lost > 0 {
		b.text(x0, maxY+l.size*0.2, i18n.F("Footnotes that did not fit: %d — full labels are in the app.", lost), l.size, true)
		maxY += lh
	}
	return maxY - y0, lost
}
