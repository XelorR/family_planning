package model

import (
	"encoding/json"
	"os"
	"testing"

	"familyplanner/internal/i18n"
)

func TestMain(m *testing.M) {
	i18n.Set(i18n.RU) // the expected strings below are Russian
	os.Exit(m.Run())
}

func TestConflictsWithTravel(t *testing.T) {
	d := Day{People: []PersonID{"papa", "son"}, Events: []Event{
		{ID: "a", Start: 9 * 60, End: 10 * 60, People: []PersonID{"papa"}},
		{ID: "b", Start: 10*60 + 15, End: 11 * 60, People: []PersonID{"papa"}, TravelBefore: 30},
		{ID: "c", Start: 9 * 60, End: 10 * 60, People: []PersonID{"son"}},
		{ID: "d", Start: 9 * 60, End: 10 * 60, People: []PersonID{"mama"}}, // mama is absent
		{ID: "e", Start: 9 * 60, End: 10 * 60, People: []PersonID{"mama"}},
	}}
	c := Conflicts(d)
	if !c["a"] || !c["b"] || c["c"] || c["d"] || c["e"] {
		t.Fatalf("conflicts = %v", c)
	}
}

func TestHumanDateAndAdd(t *testing.T) {
	if got := HumanDate("2026-12-31"); got != "31 декабря 2026, четверг" {
		t.Fatal(got)
	}
	i18n.Set(i18n.EN)
	if got := HumanDate("2026-12-31"); got != "Thursday, December 31, 2026" {
		t.Fatal(got)
	}
	if got := HeaderDate("2026-12-31"); got != "Thursday, December 31, 2026" {
		t.Fatal(got)
	}
	i18n.Set(i18n.RU)
	if got := HeaderDate("2026-12-31"); got != "Четверг, 31 декабря 2026" {
		t.Fatal(got)
	}
	if AddDays("2026-12-31", 1) != "2027-01-01" || AddDays("2027-03-01", -1) != "2027-02-28" {
		t.Fatal("AddDays")
	}
}

func TestDayJSONRoundTrip(t *testing.T) {
	d := NewDay("2026-12-31", DefaultFamily())
	d.Events = append(d.Events, Event{ID: "x", Title: "Кружок", Start: 900, End: 960, People: []PersonID{"son"},
		Help: &Help{From: "papa", To: "son"}})
	b, _ := json.Marshal(d)
	var back Day
	if err := json.Unmarshal(b, &back); err != nil || back.Events[0].Help.To != "son" || len(back.People) != 4 {
		t.Fatalf("%v %+v", err, back)
	}
	c := d.Clone()
	c.Events[0].People[0] = "mama"
	c.Events[0].Help.To = "mama"
	if d.Events[0].People[0] != "son" || d.Events[0].Help.To != "son" {
		t.Fatal("Clone is not deep")
	}
}

func TestTimeFormats(t *testing.T) {
	cases := []struct {
		m        int
		t12, h12 string
	}{
		{0, "12:00 AM", "12 AM"}, {7 * 60, "7:00 AM", "7 AM"}, {12 * 60, "12:00 PM", "12 PM"},
		{15*60 + 30, "3:30 PM", "3:30 PM"}, {21 * 60, "9:00 PM", "9 PM"}, {24 * 60, "12:00 AM", "12 AM"},
	}
	for _, c := range cases {
		if g := FormatTime(c.m, false); g != c.t12 {
			t.Errorf("FormatTime(%d) = %q, want %q", c.m, g, c.t12)
		}
		if g := FormatHour(c.m, false); g != c.h12 {
			t.Errorf("FormatHour(%d) = %q, want %q", c.m, g, c.h12)
		}
	}
	if g := FormatHour(15*60, true); g != "15:00" {
		t.Error(g)
	}
	if g := FormatRange(15*60, 16*60+30, false); g != "3:00–4:30 PM" {
		t.Error(g)
	}
	if g := FormatRange(11*60+30, 12*60+15, false); g != "11:30 AM–12:15 PM" {
		t.Error(g)
	}
	if g := FormatRange(15*60, 16*60+30, true); g != "15:00–16:30" {
		t.Error(g)
	}
}
