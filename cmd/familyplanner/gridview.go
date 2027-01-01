package main

import (
	"image"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"

	"familyplanner/internal/grid"
	"familyplanner/internal/icons"
	"familyplanner/internal/interact"
	"familyplanner/internal/model"
)

// gridView is the day grid: member headers, the time ruler, events and gestures.
type gridView struct {
	ctl    *interact.Controller
	scroll f32.Point // scroll offset of the event area, px
	l      grid.Layout
	parts  []grid.Part
	vp     image.Point // size of the event area
	origin image.Point // its top-left corner inside the widget

	hover grid.Zone

	// long press: a timer sets a flag, the frame handles it
	longGen  atomic.Int64
	longFire atomic.Int64

	// dragging a column header
	hdrTag      bool
	hdrFrom     int
	hdrTo       int
	hdrDragging bool
	hdrPressP   float32
}

func newGridView() *gridView {
	g := &gridView{ctl: interact.New(), hdrFrom: -1}
	return g
}

// metrics are sizes in pixels for the current screen density.
func (g *gridView) setupLayout(gtx layout.Context, a *appUI, size image.Point) {
	p := a.pl
	cols := p.Columns()
	start, end := grid.Range(p.Settings, p.Day)
	l := grid.Layout{Cols: cols, Start: start, End: end, Step: p.Settings.Step, Transposed: a.cfg.Transposed}
	// The grid fills the whole window:
	//  - members always share the available width (height when rotated) equally so that
	//    all columns are visible at once, including on a phone; scrolling across members
	//    appears only if a column would become narrower than minCol;
	//  - the time axis stretches if the whole day fits, and scrolls
	//    if a grid step would become smaller than minSlot.
	n := len(cols)
	narrow := size.X < gtx.Dp(600)
	minSlot := float32(gtx.Dp(18))
	slots := float32(1)
	if p.Settings.Step > 0 && end > start {
		slots = float32((end - start) / p.Settings.Step)
	}
	fill := func(avail int, min float32, parts float32) float32 {
		if parts <= 0 {
			return min
		}
		return maxf(min, float32(avail)/parts)
	}
	if l.Transposed {
		labelW := 84
		if narrow {
			labelW = 64
		}
		g.origin = image.Pt(gtx.Dp(unit.Dp(labelW)), gtx.Dp(26))
		g.vp = size.Sub(g.origin)
		l.SlotPx = fill(g.vp.X, minSlot, slots)
		l.ColPx = fill(g.vp.Y, float32(gtx.Dp(40)), float32(n))
	} else {
		rulerW := 52
		if narrow {
			rulerW = 40
		}
		g.origin = image.Pt(gtx.Dp(unit.Dp(rulerW)), gtx.Dp(34))
		g.vp = size.Sub(g.origin)
		l.SlotPx = fill(g.vp.Y, minSlot, slots)
		l.ColPx = fill(g.vp.X, float32(gtx.Dp(44)), float32(n))
	}
	scale := float32(gtx.Dp(1))
	g.ctl.Gap, g.ctl.LaneShift, g.ctl.Edge, g.ctl.TouchEdge, g.ctl.Slop = 2*scale, 10*scale, 6*scale, 14*scale, 8*scale
	g.l = l
	g.parts = grid.Parts(p.Day, cols)
	g.clampScroll()
}

func (g *gridView) clampScroll() {
	w, h := g.l.Size()
	maxX, maxY := w-float32(g.vp.X), h-float32(g.vp.Y)
	g.scroll.X = clampf(g.scroll.X, 0, maxf(0, maxX))
	g.scroll.Y = clampf(g.scroll.Y, 0, maxf(0, maxY))
}

// revealRange scrolls the time axis as little as possible so that [m0, m1) is visible.
// It runs while a new event's title is typed; any tap on the grid ends that mode, so it
// never fights with the user's own scrolling.
func (g *gridView) revealRange(m0, m1 int) {
	t0, t1 := g.l.TimePx(m0), g.l.TimePx(m1)
	s, view := &g.scroll.Y, float32(g.vp.Y)
	if g.l.Transposed {
		s, view = &g.scroll.X, float32(g.vp.X)
	}
	if view <= 0 {
		return
	}
	switch {
	case t0 < *s || t1-t0 > view:
		*s = t0
	case t1 > *s+view:
		*s = t1 - view
	}
	g.clampScroll()
}

// ScrollToMinute scrolls so that minute m is at the start of the area (when a day is opened).
func (g *gridView) ScrollToMinute(m int) {
	t := g.l.TimePx(m)
	if g.l.Transposed {
		g.scroll.X = t
	} else {
		g.scroll.Y = t
	}
	g.clampScroll()
}

// Layout draws the grid over the whole available area and handles its input.
func (g *gridView) Layout(gtx layout.Context, a *appUI) layout.Dimensions {
	size := gtx.Constraints.Max
	g.setupLayout(gtx, a, size)
	if a.dayOpened {
		// When a day is opened: scroll to the start of the working range, even if the grid extends earlier.
		// Today: scroll to the current hour (an hour before "now"), so it is obvious at a glance
		// what is happening and what comes next.
		a.dayOpened = false
		m := a.pl.Settings.DayStart
		if a.pl.Day.Date == today() {
			if now := nowMinute() - 60; now > m {
				m = now / 60 * 60
			}
		}
		g.ScrollToMinute(m)
	}
	if n := a.naming; n != nil && n.create {
		// The keyboard shrinks the grid on a phone: keep the new event's frame in view.
		g.revealRange(n.start, n.end)
	}
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()

	if len(g.l.Cols) == 0 {
		textIn(gtx, a.th, image.Rectangle{Max: size}, gtx.Dp(24), 16,
			T("Nobody is marked for this day. Mark members above the grid."), colMuted, 3, false, text.Middle)
		return layout.Dimensions{Size: size}
	}

	g.handleInput(gtx, a)
	g.handleHeader(gtx, a)

	g.drawBody(gtx, a)
	g.drawRuler(gtx, a)
	g.drawHeader(gtx, a)

	// corner above the ruler
	fillRect(gtx.Ops, image.Rectangle{Max: g.origin}, colWhite)
	return layout.Dimensions{Size: size}
}

// ---------------------------------------------------------------- input

func (g *gridView) handleInput(gtx layout.Context, a *appUI) {
	if gen := g.longFire.Swap(0); gen != 0 && gen == g.longGen.Load() {
		g.apply(gtx, a, g.ctl.Handle(interact.Input{Kind: interact.LongPress, Time: gtx.Now}, g.l, a.pl.Day, g.parts))
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  g,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll | pointer.Move,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
		})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		src := interact.Mouse
		if e.Source == pointer.Touch {
			src = interact.Touch
		}
		in := interact.Input{Source: src, SX: e.Position.X, SY: e.Position.Y,
			X: e.Position.X + g.scroll.X, Y: e.Position.Y + g.scroll.Y, Time: gtx.Now}
		switch e.Kind {
		case pointer.Scroll:
			d := e.Scroll
			if g.l.Transposed && d.X == 0 {
				d.X, d.Y = d.Y, 0 // the wheel scrolls time in the transposed view too
			}
			g.scroll = g.scroll.Add(d)
			g.clampScroll()
			continue
		case pointer.Move:
			g.hover = g.ctl.ZoneAt(g.l, a.pl.Day, g.parts, in.X, in.Y)
			continue
		case pointer.Press:
			if src == interact.Mouse && !e.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			if a.naming != nil {
				a.cancelNaming() // a click outside the title field cancels
			}
			in.Kind = interact.Press
			gtx.Execute(pointer.GrabCmd{Tag: g, ID: e.PointerID})
		case pointer.Drag:
			in.Kind = interact.Drag
		case pointer.Release:
			in.Kind = interact.Release
		case pointer.Cancel:
			in.Kind = interact.Cancel
		}
		g.apply(gtx, a, g.ctl.Handle(in, g.l, a.pl.Day, g.parts))
	}
}

func (g *gridView) apply(gtx layout.Context, a *appUI, acts []interact.Action) {
	for _, act := range acts {
		switch act.Kind {
		case interact.Create:
			if a.pl.ReadOnly != "" {
				a.flash(a.pl.ReadOnly)
				continue
			}
			a.startNaming(&naming{create: true, start: act.Start, end: act.End, people: act.People})
		case interact.Update:
			if err := a.pl.UpdateEvent(act.Event); err != nil {
				a.flash(err.Error())
			}
		case interact.Select:
			a.selected = act.EventID
		case interact.Rename:
			a.startRename(act.EventID)
		case interact.Scroll:
			g.scroll = g.scroll.Add(f32.Pt(act.DX, act.DY))
			g.clampScroll()
		case interact.StartTimer:
			gen := g.longGen.Add(1)
			w := a.w
			time.AfterFunc(interact.LongPressDelay, func() {
				g.longFire.Store(gen)
				w.Invalidate()
			})
		}
	}
	g.ctl.Selected = a.selected
	if len(acts) > 0 {
		// The bottom bar (Rigid) has already been laid out in this frame, before the grid.
		// Without a new frame it would not appear: on a phone there are no events after the finger is lifted.
		gtx.Execute(op.InvalidateCmd{})
	}
}

// handleHeader: dragging a column by its header reorders it (saved per day).
func (g *gridView) handleHeader(gtx layout.Context, a *appUI) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &g.hdrTag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		p := e.Position.X + g.scroll.X
		if g.l.Transposed {
			p = e.Position.Y + g.scroll.Y
		}
		switch e.Kind {
		case pointer.Press:
			g.hdrFrom, g.hdrTo, g.hdrPressP, g.hdrDragging = g.l.ColAt(p), g.l.ColAt(p), p, false
			gtx.Execute(pointer.GrabCmd{Tag: &g.hdrTag, ID: e.PointerID})
		case pointer.Drag:
			if g.hdrFrom < 0 {
				continue
			}
			if absf(p-g.hdrPressP) > g.ctl.Slop {
				g.hdrDragging = true
			}
			g.hdrTo = g.l.ColAt(p)
		case pointer.Release:
			if g.hdrDragging && g.hdrFrom >= 0 && g.hdrTo != g.hdrFrom {
				if err := a.pl.MoveColumn(g.hdrFrom, g.hdrTo); err != nil {
					a.flash(err.Error())
				}
			}
			g.hdrFrom, g.hdrDragging = -1, false
		case pointer.Cancel:
			g.hdrFrom, g.hdrDragging = -1, false
		}
	}
}

// ---------------------------------------------------------------- drawing

func (g *gridView) drawBody(gtx layout.Context, a *appUI) {
	ops := gtx.Ops
	vpRect := image.Rectangle{Min: g.origin, Max: g.origin.Add(g.vp)}
	area := clip.Rect(vpRect).Push(ops)
	off := op.Offset(g.origin.Sub(image.Pt(int(g.scroll.X), int(g.scroll.Y)))).Push(ops)

	l := g.l
	day := a.pl.Day
	tl, pl := l.TimeLen(), l.PeopleLen()

	// alternating columns and grid lines
	for c := range l.Cols {
		if c%2 == 1 {
			fillRect(ops, irect(l.RectTP(0, tl, float32(c)*l.ColPx, float32(c+1)*l.ColPx)), colBrand10)
		}
	}
	px := float32(gtx.Dp(1))
	for i := 0; i <= l.Slots(); i++ {
		t := float32(i) * l.SlotPx
		c := colLineSoft
		if (l.Start+i*l.Step)%60 == 0 {
			c = colLine
		}
		fillRect(ops, irect(l.RectTP(t, t+px, 0, pl)), c)
	}
	for c := 0; c <= len(l.Cols); c++ {
		p := float32(c) * l.ColPx
		fillRect(ops, irect(l.RectTP(0, tl, p, p+px)), colLine)
	}

	conflicts := model.Conflicts(day)
	preview := g.ctl.Preview()

	// links between parts of one event for non-adjacent members
	idx := grid.ColIndex(l.Cols)
	for _, e := range day.Events {
		if preview != nil && preview.ID == e.ID {
			continue
		}
		g.drawLinks(gtx, e, idx, colBrand60)
	}
	for _, p := range g.parts {
		e := day.Events[p.Event]
		faded := preview != nil && preview.ID == e.ID
		g.drawPart(gtx, a, e, p, conflicts[e.ID], e.ID == a.selected, faded)
	}
	if preview != nil {
		d := day.Clone()
		if i := d.EventIndex(preview.ID); i >= 0 {
			d.Events[i] = *preview
			g.drawLinks(gtx, *preview, idx, colBrand80)
			for _, p := range grid.Parts(d, l.Cols) {
				if d.Events[p.Event].ID == preview.ID {
					p.Lane = 0
					g.drawPart(gtx, a, *preview, p, model.Conflicts(d)[preview.ID], true, false)
				}
			}
		}
	}

	// the "now" line, only on today; the frame refreshes at the start of the next minute
	if a.pl.Day.Date == today() {
		now := time.Now()
		if m := now.Hour()*60 + now.Minute(); m >= l.Start && m <= l.End {
			t := l.TimePx(m) + l.SlotPx*float32(now.Second())/60/float32(l.Step)
			w := float32(gtx.Dp(2))
			fillRect(ops, irect(l.RectTP(t-w/2, t+w/2, 0, pl)), colBrand80)
			d := float32(gtx.Dp(8))
			box(ops, irect(l.RectTP(t-d/2, t+d/2, 0, d)), gtx.Dp(4), colBrand80, colBrand80, 0)
		}
		next := now.Truncate(time.Minute).Add(time.Minute)
		gtx.Execute(op.InvalidateCmd{At: next})
	}

	// the frame (in progress) and a new event waiting for a title
	if s, e, c0, c1, ok := g.ctl.Frame(l.Step); ok {
		g.drawFrame(gtx, a, s, e, c0, c1)
	} else if n := a.naming; n != nil && n.create {
		if c0, c1, ok := colSpan(idx, n.people); ok {
			g.drawFrame(gtx, a, n.start, n.end, c0, c1)
		}
	}

	off.Pop()
	// mouse cursor by the zone under the pointer
	var cur pointer.Cursor
	switch {
	case g.ctl.Active():
		cur = pointer.CursorGrabbing
	case g.hover == grid.ZoneBody:
		cur = pointer.CursorGrab
	case g.hover == grid.ZoneStart || g.hover == grid.ZoneEnd:
		cur = pointer.CursorRowResize
		if l.Transposed {
			cur = pointer.CursorColResize
		}
	case g.hover == grid.ZoneLo || g.hover == grid.ZoneHi:
		cur = pointer.CursorColResize
		if l.Transposed {
			cur = pointer.CursorRowResize
		}
	default:
		cur = pointer.CursorCrosshair
	}
	cur.Add(ops)
	// input area in viewport coordinates
	inOff := op.Offset(g.origin).Push(ops)
	inArea := clip.Rect{Max: g.vp}.Push(ops)
	event.Op(ops, g)
	inArea.Pop()
	inOff.Pop()
	area.Pop()
}

func colSpan(idx map[model.PersonID]int, people []model.PersonID) (int, int, bool) {
	c0, c1 := 1<<30, -1
	for _, p := range people {
		if i, ok := idx[p]; ok {
			c0, c1 = min(c0, i), max(c1, i)
		}
	}
	return c0, c1, c1 >= 0
}

func (g *gridView) drawFrame(gtx layout.Context, a *appUI, s, e, c0, c1 int) {
	l := g.l
	r := irect(l.RectTP(l.TimePx(s), l.TimePx(e), float32(c0)*l.ColPx, float32(c1+1)*l.ColPx)).Inset(gtx.Dp(2))
	box(gtx.Ops, r, gtx.Dp(6), alpha(colBrand40, 0x80), colBrand80, float32(gtx.Dp(2)))
	textIn(gtx, a.th, r, gtx.Dp(4), 12, model.FormatRange(s, e, a.pl.Settings.Clock24), colBrand80, 1, true, text.Start)
}

// drawLinks connects adjacent parts of an event with a thin line at the level of its start.
func (g *gridView) drawLinks(gtx layout.Context, e model.Event, idx map[model.PersonID]int, c colorT) {
	runs := grid.Runs(e, idx)
	if len(runs) < 2 {
		return
	}
	l := g.l
	t := l.TimePx(e.Start) + float32(gtx.Dp(10))
	w := float32(gtx.Dp(2))
	for i := 0; i+1 < len(runs); i++ {
		p0 := float32(runs[i][1]+1) * l.ColPx
		p1 := float32(runs[i+1][0]) * l.ColPx
		fillRect(gtx.Ops, irect(l.RectTP(t, t+w, p0, p1)), alpha(c, 0xb0))
	}
}

func (g *gridView) drawPart(gtx layout.Context, a *appUI, e model.Event, p grid.Part, conflict, selected, faded bool) {
	l := g.l
	ops := gtx.Ops
	r := irect(l.PartRect(e, p, g.ctl.Gap, g.ctl.LaneShift))

	// travel before and after: light stripes
	p0, p1 := float32(p.C0)*l.ColPx+g.ctl.Gap, float32(p.C1+1)*l.ColPx-g.ctl.Gap
	if e.TravelBefore > 0 {
		fillRect(ops, irect(l.RectTP(l.TimePx(e.Start-e.TravelBefore), l.TimePx(e.Start), p0, p1)), alpha(colBrand40, 0x50))
	}
	if e.TravelAfter > 0 {
		fillRect(ops, irect(l.RectTP(l.TimePx(e.End), l.TimePx(e.End+e.TravelAfter), p0, p1)), alpha(colBrand40, 0x50))
	}

	fill, stroke, width, txt := colBrand20, colBrand40, float32(gtx.Dp(1)), colText
	if conflict {
		fill, stroke, width, txt = colAmberBg, colAmber, float32(gtx.Dp(2)), colAmberTxt
	}
	if selected {
		stroke, width = colBrand80, float32(gtx.Dp(2))
	}
	if faded {
		fill, stroke, txt = alpha(fill, 0x60), alpha(stroke, 0x60), alpha(txt, 0x80)
	}
	box(ops, r, gtx.Dp(6), fill, stroke, width)

	title := e.Title
	titleRect := r
	if ic := icons.Get(e.Icon); ic != nil {
		sz := gtx.Dp(14)
		if r.Dx() > sz*3 && r.Dy() > sz {
			drawIcon(ops, ic, image.Pt(r.Min.X+gtx.Dp(4), r.Min.Y+gtx.Dp(4)), sz, txt, float32(gtx.Dp(1))*1.2)
			titleRect.Min.X += sz + gtx.Dp(3)
		}
	} else if e.Icon != "" { // unknown key (e.g. from a newer version): show it as text
		title = e.Icon + " " + title
	}
	lines := []string{title}
	if r.Dy() > gtx.Dp(34) || l.Transposed {
		meta := model.FormatRange(e.Start, e.End, a.pl.Settings.Clock24)
		if e.Help != nil {
			meta += " · " + a.pl.Family.Name(e.Help.From) + " → " + a.pl.Family.Name(e.Help.To)
		}
		lines = append(lines, meta)
	}
	pad := gtx.Dp(4)
	lineH := gtx.Dp(16)
	textIn(gtx, a.th, titleRect, pad, 13, lines[0], txt, 2, true, text.Start)
	if len(lines) > 1 && r.Dy() > lineH*2+pad {
		sub := r
		sub.Min.Y += lineH + pad/2
		if r.Dy() > gtx.Dp(52) {
			sub.Min.Y += lineH // the title may take two lines
		}
		textIn(gtx, a.th, sub, pad, 11, lines[1], alpha(txt, 0xb0), 2, false, text.Start)
	}
}

func (g *gridView) drawRuler(gtx layout.Context, a *appUI) {
	ops := gtx.Ops
	l := g.l
	var band image.Rectangle
	if l.Transposed {
		band = image.Rect(g.origin.X, 0, g.origin.X+g.vp.X, g.origin.Y)
	} else {
		band = image.Rect(0, g.origin.Y, g.origin.X, g.origin.Y+g.vp.Y)
	}
	fillRect(ops, band, colWhite)
	defer clip.Rect(band).Push(ops).Pop()
	for m := (l.Start + 59) / 60 * 60; m <= l.End; m += 60 {
		t := l.TimePx(m)
		var r image.Rectangle
		if l.Transposed {
			x := g.origin.X + int(t-g.scroll.X)
			r = image.Rect(x+gtx.Dp(3), 0, x+gtx.Dp(60), g.origin.Y)
		} else {
			y := g.origin.Y + int(t-g.scroll.Y)
			r = image.Rect(0, y-gtx.Dp(1), g.origin.X-gtx.Dp(4), y+gtx.Dp(16))
		}
		align := text.End
		if l.Transposed {
			align = text.Start
		}
		textIn(gtx, a.th, r, 0, 11, model.FormatHour(m, a.pl.Settings.Clock24), colMuted, 1, false, align)
	}
}

func (g *gridView) drawHeader(gtx layout.Context, a *appUI) {
	ops := gtx.Ops
	l := g.l
	var band image.Rectangle
	if l.Transposed {
		band = image.Rect(0, g.origin.Y, g.origin.X, g.origin.Y+g.vp.Y)
	} else {
		band = image.Rect(g.origin.X, 0, g.origin.X+g.vp.X, g.origin.Y)
	}
	fillRect(ops, band, colWhite)
	area := clip.Rect(band).Push(ops)
	for c, id := range l.Cols {
		p0 := float32(c) * l.ColPx
		var r image.Rectangle
		if l.Transposed {
			y := g.origin.Y + int(p0-g.scroll.Y)
			r = image.Rect(0, y, g.origin.X, y+int(l.ColPx))
		} else {
			x := g.origin.X + int(p0-g.scroll.X)
			r = image.Rect(x, 0, x+int(l.ColPx), g.origin.Y)
		}
		col := colNavy
		if g.hdrDragging && c == g.hdrFrom {
			box(ops, r.Inset(gtx.Dp(2)), gtx.Dp(4), colBrand20, colBrand40, 1)
			col = colBrand80
		}
		align := text.Middle
		if l.Transposed {
			align = text.Start
		}
		textIn(gtx, a.th, r, gtx.Dp(6), 14, a.pl.Family.Name(id), col, 1, true, align)
	}
	// where the column will land
	if g.hdrDragging && g.hdrTo != g.hdrFrom {
		to := g.hdrTo
		if to > g.hdrFrom {
			to++
		}
		p := float32(to) * l.ColPx
		w := gtx.Dp(3)
		var r image.Rectangle
		if l.Transposed {
			y := g.origin.Y + int(p-g.scroll.Y)
			r = image.Rect(0, y-w/2, g.origin.X, y+w-w/2)
		} else {
			x := g.origin.X + int(p-g.scroll.X)
			r = image.Rect(x-w/2, 0, x+w-w/2, g.origin.Y)
		}
		fillRect(ops, r, colBrand80)
	}
	// line under the headers
	if l.Transposed {
		fillRect(ops, image.Rect(g.origin.X-gtx.Dp(1), band.Min.Y, g.origin.X, band.Max.Y), colLine)
	} else {
		fillRect(ops, image.Rect(band.Min.X, g.origin.Y-gtx.Dp(1), band.Max.X, g.origin.Y), colLine)
	}
	// header input: coordinates relative to the strip start, scroll included
	inOff := op.Offset(g.origin).Push(ops)
	var hr image.Rectangle
	if l.Transposed {
		hr = image.Rect(-g.origin.X, 0, 0, g.vp.Y)
	} else {
		hr = image.Rect(0, -g.origin.Y, g.vp.X, 0)
	}
	hArea := clip.Rect(hr).Push(ops)
	pointer.CursorPointer.Add(ops)
	event.Op(ops, &g.hdrTag)
	hArea.Pop()
	inOff.Pop()
	area.Pop()
}

// ---------------------------------------------------------------- helpers

func clampf(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxf(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func joinNames(a *appUI, ids []model.PersonID) string {
	var s []string
	for _, id := range ids {
		s = append(s, a.pl.Family.Name(id))
	}
	return strings.Join(s, ", ")
}

func nowMinute() int {
	n := time.Now()
	return n.Hour()*60 + n.Minute()
}
