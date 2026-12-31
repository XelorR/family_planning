// Package grid — геометрия сетки дня и правки событий, без зависимостей от GUI.
//
// Всё считается в двух осях: t — ось времени, p — ось участников. Транспонирование
// только меняет, какая из них горизонтальная, поэтому логика одна для обоих видов.
package grid

import (
	"math"
	"sort"

	"familyplanner/internal/model"
)

// Settings — диапазон и шаг сетки (минуты от полуночи).
type Settings struct {
	DayStart int `json:"dayStart"`
	DayEnd   int `json:"dayEnd"`
	Step     int `json:"step"`
	// Clock24 — 24-часовой формат времени. По умолчанию — 12 часов с AM/PM:
	// детям проще понять «3 PM», чем «15:00». Общая настройка семьи (settings.json).
	Clock24 bool `json:"clock24,omitempty"`
}

func DefaultSettings() Settings { return Settings{DayStart: 7 * 60, DayEnd: 21 * 60, Step: 15} }

// Normalize приводит настройки к допустимым значениям.
func (s Settings) Normalize() Settings {
	if s.Step <= 0 || 60%s.Step != 0 {
		s.Step = 15
	}
	s.DayStart = clamp(s.DayStart/60*60, 0, 23*60)
	s.DayEnd = clamp((s.DayEnd+59)/60*60, s.DayStart+60, model.MinutesPerDay)
	return s
}

// Range — диапазон сетки для дня: настройки, расширенные до целых часов так,
// чтобы поместились все события присутствующих участников (вместе с дорогой).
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

// Layout — расположение сетки в пикселях (без заголовков).
type Layout struct {
	Cols       []model.PersonID
	Start, End int     // минуты
	Step       int     // минуты на слот
	SlotPx     float32 // пикселей на слот вдоль оси времени
	ColPx      float32 // пикселей на колонку вдоль оси участников
	Transposed bool    // false: время сверху вниз, участники в колонках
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

// Size — ширина и высота области сетки.
func (l Layout) Size() (w, h float32) {
	if l.Transposed {
		return l.TimeLen(), l.PeopleLen()
	}
	return l.PeopleLen(), l.TimeLen()
}

// ToTP переводит экранные координаты в (время, участники).
func (l Layout) ToTP(x, y float32) (t, p float32) {
	if l.Transposed {
		return x, y
	}
	return y, x
}

// RectTP строит экранный прямоугольник из интервалов по осям t и p.
func (l Layout) RectTP(t0, t1, p0, p1 float32) Rect {
	if l.Transposed {
		return Rect{t0, p0, t1, p1}
	}
	return Rect{p0, t0, p1, t1}
}

// MinuteAt — минута под координатой t, округлённая до ближайшей границы слота.
func (l Layout) MinuteAt(t float32) int {
	slots := int(math.Round(float64(t / l.SlotPx)))
	return l.Start + slots*l.Step
}

// SlotAt — начало слота, в который попадает координата t (в пределах сетки).
func (l Layout) SlotAt(t float32) int {
	s := int(math.Floor(float64(t / l.SlotPx)))
	s = clamp(s, 0, l.Slots()-1)
	return l.Start + s*l.Step
}

// ColAt — колонка под координатой p (в пределах сетки).
func (l Layout) ColAt(p float32) int {
	if len(l.Cols) == 0 {
		return 0
	}
	return clamp(int(math.Floor(float64(p/l.ColPx))), 0, len(l.Cols)-1)
}

// Cell — клетка сетки: колонка и начало слота.
type Cell struct {
	Col int
	Min int
}

func (l Layout) CellAt(x, y float32) Cell {
	t, p := l.ToTP(x, y)
	return Cell{Col: l.ColAt(p), Min: l.SlotAt(t)}
}

// CellRect — прямоугольник клетки.
func (l Layout) CellRect(c Cell) Rect {
	t0 := l.TimePx(c.Min)
	p0 := float32(c.Col) * l.ColPx
	return l.RectTP(t0, t0+l.SlotPx, p0, p0+l.ColPx)
}

// ---------------------------------------------------------------- части событий

// Part — непрерывный кусок события по соседним колонкам [C0, C1].
// Событие на несоседних участников рисуется несколькими частями.
type Part struct {
	Event int // индекс в Day.Events
	C0    int
	C1    int
	Lane  int // смещение при наложении на другие события в тех же колонках
	First bool
	Last  bool
}

// ColIndex — индекс колонки для каждого присутствующего участника.
func ColIndex(cols []model.PersonID) map[model.PersonID]int {
	m := make(map[model.PersonID]int, len(cols))
	for i, c := range cols {
		m[c] = i
	}
	return m
}

// Runs — непрерывные диапазоны колонок, занятые событием.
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

// Parts — все видимые части событий дня в порядке отрисовки
// (раньше начинающиеся — ниже; наложения получают растущий Lane).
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

// PartRect — прямоугольник части с отступами; lane сдвигает начало по оси участников.
func (l Layout) PartRect(e model.Event, p Part, gap, laneShift float32) Rect {
	t0, t1 := l.TimePx(e.Start), l.TimePx(e.End)
	p0 := float32(p.C0)*l.ColPx + gap + float32(p.Lane)*laneShift
	p1 := float32(p.C1+1)*l.ColPx - gap
	if p1-p0 < l.ColPx/3 {
		p0 = p1 - l.ColPx/3
	}
	return l.RectTP(t0+gap/2, t1-gap/2, p0, p1)
}

// Zone — часть блока под указателем.
type Zone uint8

const (
	ZoneNone  Zone = iota
	ZoneBody       // перемещение
	ZoneStart      // начало по времени
	ZoneEnd        // конец по времени
	ZoneLo         // край по участникам (левый/верхний)
	ZoneHi         // край по участникам (правый/нижний)
)

// Hit — верхняя часть под точкой и зона. edge — толщина «ручек» в пикселях.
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

// ---------------------------------------------------------------- правки

// FrameSpan — событие по рамке между двумя клетками (в любом направлении).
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

// orderPeople: видимые участники в порядке колонок, затем скрытые в исходном порядке.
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

// Move сдвигает событие на dCol колонок и dMin минут. Все видимые участники
// сдвигаются вместе и остаются в пределах колонок; скрытые не меняются.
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

// ResizeTime двигает начало (ZoneStart) или конец (ZoneEnd) к минуте m; минимум — один шаг.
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

// ResizePeople тянет край части [c0, c1] по участникам до колонки to.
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

// Reorder переносит колонку from на позицию to.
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
