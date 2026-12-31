package model

import (
	"encoding/json"
	"testing"
)

func TestConflictsWithTravel(t *testing.T) {
	d := Day{People: []PersonID{"papa", "son"}, Events: []Event{
		{ID: "a", Start: 9 * 60, End: 10 * 60, People: []PersonID{"papa"}},
		{ID: "b", Start: 10*60 + 15, End: 11 * 60, People: []PersonID{"papa"}, TravelBefore: 30},
		{ID: "c", Start: 9 * 60, End: 10 * 60, People: []PersonID{"son"}},
		{ID: "d", Start: 9 * 60, End: 10 * 60, People: []PersonID{"mama"}}, // mama отсутствует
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
		t.Fatal("Clone не глубокий")
	}
}
