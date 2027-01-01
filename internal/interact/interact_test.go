package interact

import (
	"reflect"
	"testing"
	"time"

	"familyplanner/internal/grid"
	"familyplanner/internal/model"
)

var cols = []model.PersonID{"papa", "mama", "son", "daughter"}

func setup(tr bool) (grid.Layout, model.Day) {
	l := grid.Layout{Cols: cols, Start: 420, End: 1260, Step: 15, SlotPx: 20, ColPx: 100, Transposed: tr}
	d := model.Day{People: cols, Events: []model.Event{
		{ID: "x", Title: "X", Start: 600, End: 660, People: []model.PersonID{"mama"}},
	}}
	return l, d
}

// pt: a point at (minute, column) in the given orientation, plus half a cell.
func pt(l grid.Layout, min int, col int) (float32, float32) {
	t := l.TimePx(min) + l.SlotPx/2
	p := float32(col)*l.ColPx + l.ColPx/2
	if l.Transposed {
		return t, p
	}
	return p, t
}

func in(k Kind, s Source, x, y float32) Input {
	return Input{Kind: k, Source: s, X: x, Y: y, SX: x, SY: y, Time: time.Now()}
}

func run(c *Controller, l grid.Layout, d model.Day, ins ...Input) []Action {
	var all []Action
	parts := grid.Parts(d, l.Cols)
	for _, i := range ins {
		all = append(all, c.Handle(i, l, d, parts)...)
	}
	return all
}

func TestMouseFrameDiagonal(t *testing.T) {
	for _, tr := range []bool{false, true} {
		l, d := setup(tr)
		c := New()
		x0, y0 := pt(l, 420, 0) // Dad 7:00
		x1, y1 := pt(l, 465, 1) // Mom 7:45
		acts := run(c, l, d, in(Press, Mouse, x0, y0), in(Drag, Mouse, x1, y1), in(Release, Mouse, x1, y1))
		last := acts[len(acts)-1]
		if last.Kind != Create || last.Start != 420 || last.End != 480 || !reflect.DeepEqual(last.People, cols[:2]) {
			t.Fatalf("tr=%v %+v", tr, acts)
		}
	}
}

func TestMouseMoveAndResize(t *testing.T) {
	for _, tr := range []bool{false, true} {
		l, d := setup(tr)
		c := New()
		x0, y0 := pt(l, 615, 1) // event body
		x1, y1 := pt(l, 675, 2) // +1 h, one column to the right
		acts := run(c, l, d, in(Press, Mouse, x0, y0), in(Drag, Mouse, x1, y1), in(Release, Mouse, x1, y1))
		u := acts[len(acts)-1]
		if u.Kind != Update || u.Event.Start != 660 || u.Event.End != 720 || !reflect.DeepEqual(u.Event.People, []model.PersonID{"son"}) {
			t.Fatalf("move tr=%v %+v", tr, acts)
		}
		// resize the end: press near the bottom edge
		t1 := l.TimePx(660) - 2
		p := float32(150)
		bx, by := p, t1
		ex, ey := p, l.TimePx(720)
		if tr {
			bx, by, ex, ey = by, bx, ey, ex
		}
		acts = run(c, l, d, in(Press, Mouse, bx, by), in(Drag, Mouse, ex, ey), in(Release, Mouse, ex, ey))
		u = acts[len(acts)-1]
		if u.Kind != Update || u.Event.Start != 600 || u.Event.End != 720 {
			t.Fatalf("resize tr=%v %+v", tr, acts)
		}
		// resize across people: the right edge of the part to column 3
		hx, hy := pt(l, 630, 1)
		if tr {
			hy = 1*l.ColPx + l.ColPx - 3
		} else {
			hx = 1*l.ColPx + l.ColPx - 3
		}
		tx, ty := pt(l, 630, 3)
		acts = run(c, l, d, in(Press, Mouse, hx, hy), in(Drag, Mouse, tx, ty), in(Release, Mouse, tx, ty))
		u = acts[len(acts)-1]
		if u.Kind != Update || !reflect.DeepEqual(u.Event.People, []model.PersonID{"mama", "son", "daughter"}) {
			t.Fatalf("people tr=%v %+v", tr, acts)
		}
	}
}

func TestSmallJitterIsClickNotMove(t *testing.T) {
	l, d := setup(false)
	c := New()
	x, y := pt(l, 615, 1)
	acts := run(c, l, d, in(Press, Mouse, x, y), in(Drag, Mouse, x+2, y+2), in(Release, Mouse, x+2, y+2))
	if len(acts) != 1 || acts[0].Kind != Select || acts[0].EventID != "x" {
		t.Fatalf("%+v", acts)
	}
}

func TestDoubleClickRenames(t *testing.T) {
	l, d := setup(false)
	c := New()
	x, y := pt(l, 615, 1)
	acts := run(c, l, d, in(Press, Mouse, x, y), in(Release, Mouse, x, y), in(Press, Mouse, x, y))
	if acts[len(acts)-1].Kind != Rename {
		t.Fatalf("%+v", acts)
	}
}

func TestTouchSwipeScrollsLongPressFrames(t *testing.T) {
	l, d := setup(false)
	c := New()
	x, y := pt(l, 420, 0)
	acts := run(c, l, d, in(Press, Touch, x, y), in(Drag, Touch, x, y-40), in(Drag, Touch, x, y-60), in(Release, Touch, x, y-60))
	if acts[0].Kind != StartTimer || acts[1].Kind != Scroll || acts[1].DY != 40 || acts[2].DY != 20 {
		t.Fatalf("swipe %+v", acts)
	}
	for _, a := range acts {
		if a.Kind == Create {
			t.Fatal("a swipe created an event")
		}
	}
	x1, y1 := pt(l, 465, 1)
	acts = run(c, l, d, in(Press, Touch, x, y), Input{Kind: LongPress}, in(Drag, Touch, x1, y1), in(Release, Touch, x1, y1))
	last := acts[len(acts)-1]
	if last.Kind != Create || last.Start != 420 || last.End != 480 || len(last.People) != 2 {
		t.Fatalf("long press frame %+v", acts)
	}
}

func TestTouchEventSelectThenDrag(t *testing.T) {
	l, d := setup(false)
	c := New()
	x, y := pt(l, 615, 1)
	acts := run(c, l, d, in(Press, Touch, x, y), in(Release, Touch, x, y))
	if acts[len(acts)-1].Kind != Select || c.Selected != "x" {
		t.Fatalf("tap %+v", acts)
	}
	x1, y1 := pt(l, 675, 1)
	acts = run(c, l, d, in(Press, Touch, x, y), in(Drag, Touch, x1, y1), in(Release, Touch, x1, y1))
	if acts[len(acts)-1].Kind != Update || acts[len(acts)-1].Event.Start != 660 {
		t.Fatalf("drag selected %+v", acts)
	}
	// tap on the selected event: edit the title
	acts = run(c, l, d, in(Press, Touch, x, y), in(Release, Touch, x, y))
	if acts[len(acts)-1].Kind != Rename {
		t.Fatalf("rename %+v", acts)
	}
}

func TestPreviewDuringDrag(t *testing.T) {
	l, d := setup(false)
	c := New()
	x, y := pt(l, 615, 1)
	x1, y1 := pt(l, 675, 1)
	run(c, l, d, in(Press, Mouse, x, y), in(Drag, Mouse, x1, y1))
	if p := c.Preview(); p == nil || p.Start != 660 || !c.Active() {
		t.Fatalf("preview %+v", p)
	}
	run(c, l, d, Input{Kind: Cancel})
	if c.Preview() != nil || c.Active() {
		t.Fatal("cancel")
	}
}
