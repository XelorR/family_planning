// Package model holds the planner data: members, events, the day.
// The JSON format is human-readable and versioned (the schema field).
package model

import (
	"fmt"
	"sort"
	"time"

	"familyplanner/internal/i18n"
)

const (
	SchemaVersion = 1
	MinutesPerDay = 24 * 60
	DateLayout    = "2006-01-02"
)

type PersonID string

type Person struct {
	ID       PersonID `json:"id"`
	Name     string   `json:"name"`
	Archived bool     `json:"archived,omitempty"`
}

// Help marks "who helps whom", e.g. Dad → Kostya.
type Help struct {
	From PersonID `json:"from"`
	To   PersonID `json:"to"`
}

// Event is a single event, even when it has several members.
// Start and End are minutes since midnight; End is exclusive.
type Event struct {
	ID           string     `json:"id"`
	Title        string     `json:"title"`
	Start        int        `json:"start"`
	End          int        `json:"end"`
	People       []PersonID `json:"people"`
	Icon         string     `json:"icon,omitempty"`
	TravelBefore int        `json:"travelBefore,omitempty"`
	TravelAfter  int        `json:"travelAfter,omitempty"`
	Help         *Help      `json:"help,omitempty"`
	Note         string     `json:"note,omitempty"`
	Backlog      string     `json:"backlog,omitempty"`  // ID of the backlog wish it was created from (stage 4)
	Template     string     `json:"template,omitempty"` // ID of the recurring event (stage 4)
}

func (e Event) Has(p PersonID) bool {
	for _, q := range e.People {
		if q == p {
			return true
		}
	}
	return false
}

func (e Event) Clone() Event {
	c := e
	c.People = append([]PersonID(nil), e.People...)
	if e.Help != nil {
		h := *e.Help
		c.Help = &h
	}
	return c
}

// Day is a single day: who takes part (in column order) and the events.
type Day struct {
	Schema int        `json:"schema"`
	Date   string     `json:"date"`
	People []PersonID `json:"people"`
	Events []Event    `json:"events"`
}

func (d Day) Clone() Day {
	c := d
	c.People = append([]PersonID(nil), d.People...)
	c.Events = make([]Event, len(d.Events))
	for i, e := range d.Events {
		c.Events[i] = e.Clone()
	}
	return c
}

func (d Day) Present(p PersonID) bool {
	for _, q := range d.People {
		if q == p {
			return true
		}
	}
	return false
}

func (d *Day) EventIndex(id string) int {
	for i := range d.Events {
		if d.Events[i].ID == id {
			return i
		}
	}
	return -1
}

// Family is the member list (people.json).
type Family struct {
	Schema int      `json:"schema"`
	People []Person `json:"people"`
}

// DefaultFamily is the default member set; names use the interface language at creation time.
func DefaultFamily() Family {
	return Family{Schema: SchemaVersion, People: []Person{
		{ID: "papa", Name: i18n.T("Dad")}, {ID: "mama", Name: i18n.T("Mom")},
		{ID: "son", Name: i18n.T("Son")}, {ID: "daughter", Name: i18n.T("Daughter")},
	}}
}

func (f Family) Clone() Family {
	return Family{Schema: f.Schema, People: append([]Person(nil), f.People...)}
}

func (f Family) Find(id PersonID) (Person, bool) {
	for _, p := range f.People {
		if p.ID == id {
			return p, true
		}
	}
	return Person{}, false
}

func (f Family) Name(id PersonID) string {
	if p, ok := f.Find(id); ok {
		return p.Name
	}
	return string(id)
}

// Active returns the non-archived members in list order.
func (f Family) Active() []PersonID {
	var out []PersonID
	for _, p := range f.People {
		if !p.Archived {
			out = append(out, p.ID)
		}
	}
	return out
}

// NewDay is the default day: all active members, no events.
func NewDay(date string, f Family) Day {
	return Day{Schema: SchemaVersion, Date: date, People: f.Active(), Events: []Event{}}
}

// ---------------------------------------------------------------- time

func ParseDate(s string) (time.Time, error) { return time.ParseInLocation(DateLayout, s, time.Local) }

func FormatHM(m int) string {
	if m < 0 {
		m = 0
	}
	return fmt.Sprintf("%d:%02d", m/60, m%60)
}

// h12 returns the hour on a 12-hour clock and the AM/PM suffix. 0:00 and 24:00 are 12 AM, 12:00 is 12 PM.
func h12(m int) (h, mm int, suffix string) {
	if m < 0 {
		m = 0
	}
	m %= MinutesPerDay
	h, mm, suffix = m/60, m%60, "AM"
	if h >= 12 {
		suffix = "PM"
	}
	if h %= 12; h == 0 {
		h = 12
	}
	return h, mm, suffix
}

// FormatTime: "15:30" or "3:30 PM".
func FormatTime(m int, h24 bool) string {
	if h24 {
		return FormatHM(m)
	}
	h, mm, suf := h12(m)
	return fmt.Sprintf("%d:%02d %s", h, mm, suf)
}

// FormatHour is the ruler label: "15:00" or "3 PM" (for a whole hour).
func FormatHour(m int, h24 bool) string {
	if h24 || m%60 != 0 {
		return FormatTime(m, h24)
	}
	h, _, suf := h12(m)
	return fmt.Sprintf("%d %s", h, suf)
}

// FormatRange: "15:00–16:30", "3:00–4:30 PM" or "11:30 AM–12:15 PM".
func FormatRange(s, e int, h24 bool) string {
	if h24 {
		return FormatHM(s) + "–" + FormatHM(e)
	}
	hs, ms, ss := h12(s)
	_, _, se := h12(e)
	if ss == se {
		return fmt.Sprintf("%d:%02d–%s", hs, ms, FormatTime(e, false))
	}
	return FormatTime(s, false) + "–" + FormatTime(e, false)
}

// HumanDate: "Thursday, December 31, 2026" in the interface language (see i18n.HumanDate).
func HumanDate(date string) string {
	t, err := ParseDate(date)
	if err != nil {
		return date
	}
	return i18n.HumanDate(t)
}

func AddDays(date string, n int) string {
	t, err := ParseDate(date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, n).Format(DateLayout)
}

// ---------------------------------------------------------------- overlaps

// Conflicts returns the IDs of events that, for at least one present member,
// overlap in time with another event (travel time included).
func Conflicts(d Day) map[string]bool {
	out := map[string]bool{}
	type iv struct {
		s, e int
		id   string
	}
	for _, p := range d.People {
		var ivs []iv
		for _, e := range d.Events {
			if e.Has(p) {
				ivs = append(ivs, iv{e.Start - e.TravelBefore, e.End + e.TravelAfter, e.ID})
			}
		}
		sort.Slice(ivs, func(i, j int) bool { return ivs[i].s < ivs[j].s })
		for i := range ivs {
			for j := i + 1; j < len(ivs) && ivs[j].s < ivs[i].e; j++ {
				out[ivs[i].id], out[ivs[j].id] = true, true
			}
		}
	}
	return out
}

// NewID is a short unique identifier with a prefix.
func NewID(prefix string, now time.Time, rnd uint32) string {
	return fmt.Sprintf("%s%s%04x", prefix, base36(now.UnixMilli()), rnd&0xffff)
}

func base36(v int64) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	if v <= 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{digits[v%36]}, b...)
		v /= 36
	}
	return string(b)
}

// HeaderDate is the sheet header date in the interface language (see i18n.HeaderDate).
func HeaderDate(date string) string {
	t, err := ParseDate(date)
	if err != nil {
		return date
	}
	return i18n.HeaderDate(t)
}
