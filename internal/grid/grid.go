// Package grid holds the day-grid geometry and event edits, with no GUI dependencies.
//
// Everything is computed on two axes: t is the time axis, p is the people axis.
// Transposing only changes which of them is horizontal, so one code path serves both views.
package grid

import (
	"math"
	"sort"

	"familyplanner/internal/model"
)

// Settings is the grid range and step (minutes since midnight).
type Settings struct {
	DayStart int `json:"dayStart"`
	DayEnd   int `json:"dayEnd"`
	Step     int `json:"step"`
	// Clock24 selects the 24-hour clock. The default is 12 hours with AM/PM:
	// "3 PM" is easier for kids than "15:00". Shared family setting (settings.json).
	Clock24 bool `json:"clock24,omitempty"`
}

func DefaultSettings() Settings { return Settings{DayStart: 7 * 60, DayEnd: 21 * 60, Step: 15} }

// Normalize clamps the settings to valid values.
func (s Settings) Normalize() Settings {
	if s.Step <= 0 || 60%s.Step != 0 {
		s.Step = 15
	}
	s.DayStart = clamp(s.DayStart/60*60, 0, 23*60)
	s.DayEnd = clamp((s.DayEnd+59)/60*60, s.DayStart+60, model.MinutesPerDay)
	return s
}

// Range is the grid range for a day: the settings widened to whole hours so that
// every event of the present members (including travel time) fits.
func Range(s Settings, d model.Day) (start, end int) {
	s = s.Normalize()
	start, end = s.DayStart, s.DayEnd
	for _, e := range d.Events {
		visible := false
		for _, p := range e.People {
			if d.Present(p) {
				visible = true
				break
			}
		}
		if !visible {
			continue
		}
		if v := e.Start - e.TravelBefore; v < start {
			start = v
		}
		if v := e.End + e.TravelAfter; v > end {
			end = v
		}
	}
	start = clamp(start/60*60, 0, model.MinutesPerDay-60)
	end = clamp((end+59)/60*60, start+60, model.MinutesPerDay)
	return start, end
}

// Layout is the grid placement in pixels (without headers).
type Layout struct {
	Cols       []model.PersonID
	Start, End int     // minutes
	Step       int     // minutes per slot
	SlotPx     float32 // pixels per slot along the time axis
	ColPx      float32 // pixels per column along the people axis
	Transposed bool    // false: time runs top to bottom, people are columns
}

type Rect struct{ X0, Y0, X1, Y1 float32 }

func (r Rect) Contains(x, y float32) bool { return x >= r.X0 && x < r.X1 && y >= r.Y0 && y < r.Y1 }
func (r Rect) Empty() bool                { return r.X1 <= r.X0 || r.Y1 <= r.Y0 }

func (l Layout) Slots() int         { return (l.End - l.Start) / l.Step }
func (l Layout) TimeLen() float32   { return float32(l.Slots()) * l.SlotPx }
func (l Layout) PeopleLen() float32 { return float32(len(l.Cols)) * l.ColPx }
func (l Layout) TimePx(min int) float32 {
	return float32(min-l.Start) / float32(l.Step) * l.SlotPx
}

// Size is the width and height of the grid area.
func (l Layout) Size() (w, h float32) {
	if l.Transposed {
		return l.TimeLen(), l.PeopleLen()
	}
	return l.PeopleLen(), l.TimeLen()
}

// ToTP converts screen coordinates to (time, people).
func (l Layout) ToTP(x, y float32) (t, p float32) {
	if l.Transposed {
		return x, y
	}
	return y, x
}

// RectTP builds a screen rectangle from intervals on the t and p axes.
func (l Layout) RectTP(t0, t1, p0, p1 float32) Rect {
	if l.Transposed {
		return Rect{t0, p0, t1, p1}
	}
	return Rect{p0, t0, p1, t1}
}

// MinuteAt is the minute under coordinate t, rounded to the nearest slot boundary.
func (l Layout) MinuteAt(t float32) int {
	slots := int(math.Round(float64(t / l.SlotPx)))
	return l.Start + slots*l.Step
}

// SlotAt is the start of the slot containing coordinate t (clamped to the grid).
func (l Layout) SlotAt(t float32) int {
	s := int(math.Floor(float64(t / l.SlotPx)))
	s = clamp(s, 0, l.Slots()-1)
	return l.Start + s*l.Step
}

// ColAt is the column under coordinate p (clamped to the grid).
func (l Layout) ColAt(p float32) int {
	if len(l.Cols) == 0 {
		return 0
	}
	return clamp(int(math.Floor(float64(p/l.ColPx))), 0, len(l.Cols)-1)
}

// Cell is a grid cell: a column and a slot start.
type Cell struct {
	Col int
	Min int
}

func (l Layout) CellAt(x, y float32) Cell {
	t, p := l.ToTP(x, y)
	return Cell{Col: l.ColAt(p), Min: l.SlotAt(t)}
}

// CellRect is the rectangle of a cell.
func (l Layout) CellRect(c Cell) Rect {
	t0 := l.TimePx(c.Min)
	p0 := float32(c.Col) * l.ColPx
	return l.RectTP(t0, t0+l.SlotPx, p0, p0+l.ColPx)
}

// ---------------------------------------------------------------- event parts

// Part is a contiguous piece of an event across adjacent columns [C0, C1].
// An event for non-adjacent members is drawn as several parts.
type Part struct {
	Event int // index into Day.Events
	C0    int
	C1    int
	Lane  int // offset when overlapping other events in the same columns
	First bool
	Last  bool
}

// ColIndex is the column index of every present member.
func ColIndex(cols []model.PersonID) map[model.PersonID]int {
	m := make(map[model.PersonID]int, len(cols))
	for i, c := range cols {
		m[c] = i
	}
	return m
}

// Runs are the contiguous column ranges occupied by an event.
func Runs(e model.Event, idx map[model.PersonID]int) [][2]int {
	var cs []int
	for _, p := range e.People {
		if i, ok := idx[p]; ok {
			cs = append(cs, i)
		}
	}
	if len(cs) == 0 {
		return nil
	}
	sort.Ints(cs)
	var runs [][2]int
	start, prev := cs[0], cs[0]
	for _, c := range cs[1:] {
		if c == prev {
			continue
		}
		if c != prev+1 {
			runs = append(runs, [2]int{start, prev})
			start = c
		}
		prev = c
	}
	return append(runs, [2]int{start, prev})
}

// Parts are all visible event parts of the day in drawing order
// (earlier starts are drawn below; overlaps get an increasing Lane).
func Parts(d model.Day, cols []model.PersonID) []Part {
	idx := ColIndex(cols)
	order := make([]int, len(d.Events))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ea, eb := d.Events[order[a]], d.Events[order[b]]
		if ea.Start != eb.Start {
			return ea.Start < eb.Start
		}
		return ea.End-ea.Start > eb.End-eb.Start
	})
	var parts []Part
	for _, ei := range order {
		runs := Runs(d.Events[ei], idx)
		for ri, r := range runs {
			p := Part{Event: ei, C0: r[0], C1: r[1], First: ri == 0, Last: ri == len(runs)-1}
			e := d.Events[ei]
			used := map[int]bool{}
			for _, q := range parts {
				o := d.Events[q.Event]
				if q.Event != ei && o.Start < e.End && e.Start < o.End && q.C0 <= p.C1 && p.C0 <= q.C1 {
					used[q.Lane] = true
				}
			}
			for used[p.Lane] {
				p.Lane++
			}
			parts = append(parts, p)
		}
	}
	return parts
}

// PartRect is the padded rectangle of a part; lane shifts the start along the people axis.
func (l Layout) PartRect(e model.Event, p Part, gap, laneShift float32) Rect {
	t0, t1 := l.TimePx(e.Start), l.TimePx(e.End)
	p0 := float32(p.C0)*l.ColPx + gap + float32(p.Lane)*laneShift
	p1 := float32(p.C1+1)*l.ColPx - gap
	if p1-p0 < l.ColPx/3 {
		p0 = p1 - l.ColPx/3
	}
	return l.RectTP(t0+gap/2, t1-gap/2, p0, p1)
}

// Zone is the part of a block under the pointer.
type Zone uint8

const (
	ZoneNone  Zone = iota
	ZoneBody       // move
	ZoneStart      // start time
	ZoneEnd        // end time
	ZoneLo         // people edge (left/top)
	ZoneHi         // people edge (right/bottom)
)

// Hit returns the topmost part under a point and the zone. edge is the handle thickness in pixels.
func (l Layout) Hit(d model.Day, parts []Part, x, y, gap, laneShift, edge float32) (int, Zone) {
	for i := len(parts) - 1; i >= 0; i-- {
		p := parts[i]
		r := l.PartRect(d.Events[p.Event], p, gap, laneShift)
		if !r.Contains(x, y) {
			continue
		}
		t, pp := l.ToTP(x, y)
		var t0, t1, p0, p1 float32
		if l.Transposed {
			t0, t1, p0, p1 = r.X0, r.X1, r.Y0, r.Y1
		} else {
			t0, t1, p0, p1 = r.Y0, r.Y1, r.X0, r.X1
		}
		e := edge
		if lim := (t1 - t0) / 3; e > lim {
			e = lim
		}
		pe := edge
		if lim := (p1 - p0) / 4; pe > lim {
			pe = lim
		}
		switch {
		case t-t0 < e:
			return i, ZoneStart
		case t1-t < e:
			return i, ZoneEnd
		case pp-p0 < pe:
			return i, ZoneLo
		case p1-pp < pe:
			return i, ZoneHi
		}
		return i, ZoneBody
	}
	return -1, ZoneNone
}

// ---------------------------------------------------------------- edits

// FrameSpan is the event spanned by a frame between two cells (in any direction).
func FrameSpan(a, b Cell, step int) (start, end, c0, c1 int) {
	start, end = a.Min, b.Min
	if end < start {
		start, end = end, start
	}
	end += step
	c0, c1 = a.Col, b.Col
	if c1 < c0 {
		c0, c1 = c1, c0
	}
	return
}

// orderPeople: visible members in column order, then hidden ones in their original order.
func orderPeople(visible map[int]bool, cols []model.PersonID, hidden []model.PersonID) []model.PersonID {
	var out []model.PersonID
	for i, c := range cols {
		if visible[i] {
			out = append(out, c)
		}
	}
	return append(out, hidden...)
}

func split(e model.Event, cols []model.PersonID) (vis map[int]bool, hidden []model.PersonID) {
	idx := ColIndex(cols)
	vis = map[int]bool{}
	for _, p := range e.People {
		if i, ok := idx[p]; ok {
			vis[i] = true
		} else {
			hidden = append(hidden, p)
		}
	}
	return
}

// Move shifts an event by dCol columns and dMin minutes. All visible members
// move together and stay within the columns; hidden ones are unchanged.
func Move(orig model.Event, cols []model.PersonID, dCol, dMin int) model.Event {
	e := orig.Clone()
	vis, hidden := split(orig, cols)
	if len(vis) > 0 && dCol != 0 {
		lo, hi := len(cols), -1
		for i := range vis {
			lo, hi = min(lo, i), max(hi, i)
		}
		dCol = clamp(dCol, -lo, len(cols)-1-hi)
		shifted := map[int]bool{}
		for i := range vis {
			shifted[i+dCol] = true
		}
		e.People = orderPeople(shifted, cols, hidden)
	}
	dur := orig.End - orig.Start
	e.Start = clamp(orig.Start+dMin, 0, model.MinutesPerDay-dur)
	e.End = e.Start + dur
	return e
}

// ResizeTime moves the start (ZoneStart) or end (ZoneEnd) to minute m; the minimum is one step.
func ResizeTime(orig model.Event, z Zone, m, step int) model.Event {
	e := orig.Clone()
	switch z {
	case ZoneStart:
		e.Start = clamp(m, 0, orig.End-step)
	case ZoneEnd:
		e.End = clamp(m, orig.Start+step, model.MinutesPerDay)
	}
	return e
}

// ResizePeople drags the people edge of part [c0, c1] to column to.
func ResizePeople(orig model.Event, cols []model.PersonID, c0, c1 int, z Zone, to int) model.Event {
	e := orig.Clone()
	vis, hidden := split(orig, cols)
	n0, n1 := c0, c1
	switch z {
	case ZoneLo:
		n0 = clamp(to, 0, c1)
	case ZoneHi:
		n1 = clamp(to, c0, len(cols)-1)
	default:
		return e
	}
	for i := c0; i <= c1; i++ {
		delete(vis, i)
	}
	for i := n0; i <= n1; i++ {
		vis[i] = true
	}
	e.People = orderPeople(vis, cols, hidden)
	return e
}

// Reorder moves column from to position to.
func Reorder(cols []model.PersonID, from, to int) []model.PersonID {
	out := append([]model.PersonID(nil), cols...)
	if from < 0 || from >= len(out) {
		return out
	}
	to = clamp(to, 0, len(out)-1)
	c := out[from]
	out = append(out[:from], out[from+1:]...)
	out = append(out[:to], append([]model.PersonID{c}, out[to:]...)...)
	return out
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
