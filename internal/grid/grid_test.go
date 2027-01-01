package grid

import (
	"reflect"
	"testing"

	"familyplanner/internal/model"
)

var four = []model.PersonID{"papa", "mama", "son", "daughter"}

func lay(tr bool) Layout {
	return Layout{Cols: four, Start: 420, End: 1260, Step: 15, SlotPx: 20, ColPx: 100, Transposed: tr}
}

func TestRangeExpands(t *testing.T) {
	d := model.Day{People: []model.PersonID{"papa"}, Events: []model.Event{
		{ID: "a", Start: 6*60 + 30, End: 7 * 60, People: []model.PersonID{"papa"}},
		{ID: "b", Start: 21 * 60, End: 22*60 + 10, People: []model.PersonID{"papa"}},
		{ID: "c", Start: 2 * 60, End: 3 * 60, People: []model.PersonID{"mama"}}, // hidden
	}}
	s, e := Range(DefaultSettings(), d)
	if s != 6*60 || e != 23*60 {
		t.Fatalf("range %d..%d", s, e)
	}
	if s, e := Range(DefaultSettings(), model.Day{}); s != 420 || e != 1260 {
		t.Fatalf("default %d..%d", s, e)
	}
}

func TestCellAtBothOrientations(t *testing.T) {
	for _, tr := range []bool{false, true} {
		l := lay(tr)
		// column 1 (Mom), 8:00 → t = 4 slots * 20 = 80, p = 150
		x, y := float32(150), float32(85)
		if tr {
			x, y = y, x
		}
		if c := l.CellAt(x, y); c != (Cell{Col: 1, Min: 480}) {
			t.Fatalf("tr=%v cell %+v", tr, c)
		}
		w, h := l.Size()
		if (!tr && (w != 400 || h != 1120)) || (tr && (w != 1120 || h != 400)) {
			t.Fatalf("size %v %v", w, h)
		}
	}
}

// Acceptance criterion: a frame from Dad 7:00 to the adjacent column 8:00 is one shared event.
func TestFrameAcrossNeighbours(t *testing.T) {
	l := lay(false)
	a := l.CellAt(10, 5)                    // Dad, 7:00
	b := l.CellAt(150, 4*20-1)              // Mom (adjacent column), slot 7:45
	s, e, c0, c1 := FrameSpan(b, a, l.Step) // direction does not matter
	if s != 420 || e != 480 || c0 != 0 || c1 != 1 {
		t.Fatalf("%d %d %d %d", s, e, c0, c1)
	}
}

func TestRunsAndParts(t *testing.T) {
	d := model.Day{People: four, Events: []model.Event{
		{ID: "x", Start: 480, End: 540, People: []model.PersonID{"papa", "son", "daughter", "ghost"}},
		{ID: "y", Start: 500, End: 560, People: []model.PersonID{"son"}},
	}}
	parts := Parts(d, four)
	if len(parts) != 3 {
		t.Fatalf("parts %+v", parts)
	}
	if parts[0].C0 != 0 || parts[0].C1 != 0 || !parts[0].First || parts[0].Last {
		t.Fatalf("p0 %+v", parts[0])
	}
	if parts[1].C0 != 2 || parts[1].C1 != 3 || !parts[1].Last {
		t.Fatalf("p1 %+v", parts[1])
	}
	if parts[2].Event != 1 || parts[2].Lane != 1 {
		t.Fatalf("an overlap must get lane 1: %+v", parts[2])
	}
}

func TestHitZones(t *testing.T) {
	for _, tr := range []bool{false, true} {
		l := lay(tr)
		d := model.Day{People: four, Events: []model.Event{{ID: "x", Start: 480, End: 600, People: []model.PersonID{"mama"}}}}
		parts := Parts(d, four)
		pt := func(tm, p float32) (float32, float32) {
			if tr {
				return tm, p
			}
			return p, tm
		}
		cases := []struct {
			t, p float32
			z    Zone
		}{
			{l.TimePx(480) + 3, 150, ZoneStart},
			{l.TimePx(600) - 3, 150, ZoneEnd},
			{l.TimePx(540), 105, ZoneLo},
			{l.TimePx(540), 195, ZoneHi},
			{l.TimePx(540), 150, ZoneBody},
			{l.TimePx(540), 50, ZoneNone},
		}
		for _, c := range cases {
			x, y := pt(c.t, c.p)
			_, z := l.Hit(d, parts, x, y, 2, 8, 8)
			if z != c.z {
				t.Errorf("tr=%v t=%v p=%v: zone %v, want %v", tr, c.t, c.p, z, c.z)
			}
		}
	}
}

func TestMoveKeepsHiddenAndClamps(t *testing.T) {
	cols := []model.PersonID{"papa", "mama", "son"}
	e := model.Event{Start: 480, End: 540, People: []model.PersonID{"mama", "ghost", "son"}}
	m := Move(e, cols, -5, 30)
	if !reflect.DeepEqual(m.People, []model.PersonID{"papa", "mama", "ghost"}) || m.Start != 510 || m.End != 570 {
		t.Fatalf("move %+v", m)
	}
	m = Move(e, cols, 5, -10000)
	if !reflect.DeepEqual(m.People, []model.PersonID{"mama", "son", "ghost"}) || m.Start != 0 || m.End != 60 {
		t.Fatalf("clamp %+v", m)
	}
	if e.People[0] != "mama" {
		t.Fatal("original was modified")
	}
}

func TestResize(t *testing.T) {
	e := model.Event{Start: 480, End: 540, People: []model.PersonID{"papa"}}
	if r := ResizeTime(e, ZoneEnd, 480, 15); r.End != 495 {
		t.Fatalf("min duration %+v", r)
	}
	if r := ResizeTime(e, ZoneStart, 420, 15); r.Start != 420 || r.End != 540 {
		t.Fatalf("start %+v", r)
	}
	cols := []model.PersonID{"papa", "mama", "son", "daughter"}
	r := ResizePeople(e, cols, 0, 0, ZoneHi, 2)
	if !reflect.DeepEqual(r.People, []model.PersonID{"papa", "mama", "son"}) {
		t.Fatalf("widen %+v", r.People)
	}
	r = ResizePeople(r, cols, 0, 2, ZoneLo, 2)
	if !reflect.DeepEqual(r.People, []model.PersonID{"son"}) {
		t.Fatalf("narrow %+v", r.People)
	}
	// non-adjacent parts: only the dragged part is edited
	x := model.Event{People: []model.PersonID{"papa", "son", "ghost"}}
	r = ResizePeople(x, cols, 2, 2, ZoneHi, 3)
	if !reflect.DeepEqual(r.People, []model.PersonID{"papa", "son", "daughter", "ghost"}) {
		t.Fatalf("part %+v", r.People)
	}
}

func TestReorder(t *testing.T) {
	if got := Reorder(four, 0, 3); !reflect.DeepEqual(got, []model.PersonID{"mama", "son", "daughter", "papa"}) {
		t.Fatal(got)
	}
	if got := Reorder(four, 3, 0); !reflect.DeepEqual(got, []model.PersonID{"daughter", "papa", "mama", "son"}) {
		t.Fatal(got)
	}
}

func BenchmarkPartsAndHit(b *testing.B) {
	d := model.Day{People: four}
	for i := 0; i < 40; i++ {
		d.Events = append(d.Events, model.Event{ID: string(rune('a' + i)), Start: 420 + i*20, End: 480 + i*20, People: four[:1+i%4]})
	}
	l := lay(false)
	for i := 0; i < b.N; i++ {
		p := Parts(d, four)
		l.Hit(d, p, 150, 400, 2, 8, 8)
	}
}
