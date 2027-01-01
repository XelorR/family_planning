package sheet

import (
	"os"
	"strings"
	"testing"
	"unicode"

	"familyplanner/internal/grid"
	"familyplanner/internal/i18n"
	"familyplanner/internal/model"
)

// Тесты листа написаны на русских данных и проверяют русские надписи.
func TestMain(m *testing.M) {
	i18n.Set(i18n.RU)
	os.Exit(m.Run())
}

// Английский лист: те же правила, английские надписи.
func TestEnglishSheet(t *testing.T) {
	i18n.Set(i18n.EN)
	defer i18n.Set(i18n.RU)
	d, fam := Sample("2026-12-31", 4)
	for i := 0; i < 60; i++ {
		d.Events = append(d.Events, model.Event{ID: "s" + string(rune('a'+i%26)) + string(rune('a'+i/26)),
			Title: "A very long event title number " + strings.Repeat("x", i%7+1), Start: i * 20, End: i*20 + 15,
			People: []model.PersonID{d.People[i%4]}})
	}
	// Слова из данных (имена, названия) — не надписи листа, их не переводят.
	data := map[string]bool{}
	add := func(x string) {
		for _, w := range strings.FieldsFunc(x, func(r rune) bool { return !unicode.IsLetter(r) }) {
			data[w] = true
		}
	}
	for _, p := range fam.People {
		add(p.Name)
	}
	for _, e := range d.Events {
		add(e.Title)
		add(e.Note)
	}
	p := Build(d, fam, grid.DefaultSettings(), d.People, Options{Orientation: Portrait})
	found := false
	for _, it := range p.Items {
		if strings.HasPrefix(it.Text, "Footnotes that did not fit") {
			found = true
		}
		for _, w := range strings.FieldsFunc(it.Text, func(r rune) bool { return !unicode.IsLetter(r) }) {
			if unicode.Is(unicode.Cyrillic, []rune(w)[0]) && !data[w] {
				t.Errorf("русская надпись на английском листе: %q (%q)", w, it.Text)
			}
		}
	}
	if p.Lost > 0 != found {
		t.Errorf("Lost=%d, предупреждение=%v", p.Lost, found)
	}
}
