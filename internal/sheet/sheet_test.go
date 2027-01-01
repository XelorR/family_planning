package sheet

import (
	"strings"
	"testing"

	"familyplanner/internal/grid"
	"familyplanner/internal/model"
)

func check(t *testing.T, name string, p Page, d model.Day, cols []model.PersonID, blank bool) {
	t.Helper()
	all := ""
	for _, it := range p.Items {
		xs, ys := []float64{it.X0}, []float64{it.Y0}
		switch it.Kind {
		case KLine, KRect:
			xs, ys = append(xs, it.X1), append(ys, it.Y1)
		case KText:
			if it.Rot {
				xs = append(xs, it.X0-it.Size*0.8)
				ys = append(ys, it.Y0-width(it.Text, it.Size, it.Bold))
			} else {
				xs = append(xs, it.X0+width(it.Text, it.Size, it.Bold))
				ys = append(ys, it.Y0-it.Size*0.8)
			}
			all += it.Text + "\n"
			if it.Size < 5 {
				t.Errorf("%s: text too small %q %.1f", name, it.Text, it.Size)
			}
		case KPoly:
			xs, ys = nil, nil
			for _, q := range it.Pts {
				xs, ys = append(xs, q.X), append(ys, q.Y)
			}
		}
		for _, x := range xs {
			if x < 5*mm || x > p.W-5*mm {
				t.Errorf("%s: x=%.1f outside the margins (%v %q)", name, x, it.Kind, it.Text)
			}
		}
		for _, y := range ys {
			if y < 5*mm || y > p.H-5*mm {
				t.Errorf("%s: y=%.1f outside the margins (%v %q)", name, y, it.Kind, it.Text)
			}
		}
	}
	flat := strings.Join(strings.Fields(all), " ")
	if !strings.Contains(flat, model.HeaderDate(d.Date)) {
		t.Errorf("%s: no date in the header", name)
	}
	if blank {
		if p.Footnotes != 0 {
			t.Errorf("%s: the blank template has footnotes", name)
		}
		return
	}
	if p.Lost != 0 {
		t.Errorf("%s: %d footnotes lost", name, p.Lost)
	}
	// Every visible event is printed in full: in its block or in a footnote.
	present := map[model.PersonID]bool{}
	for _, c := range cols {
		present[c] = true
	}
	for _, e := range d.Events {
		vis := false
		for _, q := range e.People {
			vis = vis || present[q]
		}
		words := strings.Fields(e.Title + " " + e.Note)
		for _, w := range words {
			if vis && !strings.Contains(flat, w) {
				t.Errorf("%s: word %q from %q is not printed", name, w, e.Title)
			}
		}
		if !vis && strings.Contains(flat, e.Title) {
			t.Errorf("%s: an absent member's event is printed: %s", name, e.Title)
		}
	}
}

func TestSheets(t *testing.T) {
	for _, n := range []int{1, 2, 4} {
		d, fam := Sample("2026-12-31", n)
		for _, o := range []Orientation{Portrait, Landscape} {
			for _, blank := range []bool{false, true} {
				name := strings.Join([]string{o.String(), map[bool]string{true: "template", false: "day"}[blank]}, "/")
				p := Build(d, fam, grid.DefaultSettings(), d.People, Options{Orientation: o, Blank: blank})
				if o == Portrait && (p.W != A4W || p.H != A4H) || o == Landscape && (p.W != A4H || p.H != A4W) {
					t.Fatalf("%s: size %vx%v", name, p.W, p.H)
				}
				check(t, name, p, d, d.People, blank)
				if !blank && p.Footnotes == 0 {
					t.Errorf("%s/%d: footnotes expected for 15-minute events", name, n)
				}
			}
		}
	}
}

func TestStress(t *testing.T) {
	d, fam := Sample("2026-12-31", 4)
	// 60 short events with long titles and the full 24-hour range
	for i := 0; i < 60; i++ {
		d.Events = append(d.Events, model.Event{ID: "s" + string(rune('a'+i%26)) + string(rune('a'+i/26)),
			Title: "Очень длинное название события номер " + strings.Repeat("ж", i%7+1), Start: i * 20, End: i*20 + 15,
			People: []model.PersonID{d.People[i%4]}, Note: "заметка к событию"})
	}
	for _, o := range []Orientation{Portrait, Landscape} {
		p := Build(d, fam, grid.DefaultSettings(), d.People, Options{Orientation: o})
		// lost footnotes are allowed here, but the sheet must say so
		found := false
		for _, it := range p.Items {
			if strings.HasPrefix(it.Text, "Не поместилось сносок") {
				found = true
			}
		}
		if p.Lost > 0 != found {
			t.Errorf("%s: Lost=%d, warning=%v", o, p.Lost, found)
		}
		t.Logf("%s: %d footnotes, %d did not fit", o, p.Footnotes, p.Lost)
	}
}

func TestExcludedPersonHidden(t *testing.T) {
	d, fam := Sample("2026-12-31", 4)
	cols := []model.PersonID{"mama", "son"}
	p := Build(d, fam, grid.DefaultSettings(), cols, Options{})
	check(t, "two of four", p, d, cols, false)
	for _, it := range p.Items {
		if it.Text == "Папа" || it.Text == "Аня" {
			t.Errorf("an absent member is printed: %q", it.Text)
		}
	}
}

func BenchmarkBuild(b *testing.B) {
	d, fam := Sample("2026-12-31", 4)
	for i := 0; i < b.N; i++ {
		Build(d, fam, grid.DefaultSettings(), d.People, Options{Orientation: Landscape})
	}
}
