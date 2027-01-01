package rtsync

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"

	"familyplanner/internal/grid"
	"familyplanner/internal/model"
	"familyplanner/internal/sheet"
)

func indent(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

func regsOf(t *testing.T, content []byte) map[string]Reg {
	t.Helper()
	f, _, err := flatten(content, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	regs := map[string]Reg{}
	i := uint64(1)
	// метки маркеров — в порядке документа, как при настоящей загрузке
	_, order, _ := flatten(content, func(string) bool { return false })
	for _, k := range order {
		regs[k] = Reg{V: f[k], T: i, N: "a"}
		i++
	}
	for k, v := range f {
		if _, ok := regs[k]; !ok {
			regs[k] = Reg{V: v, T: i, N: "a"}
			i++
		}
	}
	return regs
}

// Слитый файл совпадает байт в байт с тем, что пишет сама программа:
// иначе каждая синхронизация выглядела бы для Syncthing как правка.
func TestMaterializeMatchesProgramOutput(t *testing.T) {
	d, fam := sheet.Sample("2026-12-31", 4)
	d.Events[1].Help = &model.Help{From: "papa", To: "son"}
	s := grid.DefaultSettings()
	s.Clock24 = true
	for name, v := range map[string]any{"day": d, "family": fam, "settings": s, "empty day": model.NewDay("2027-01-01", fam)} {
		want := indent(t, v)
		got := materialize(regsOf(t, want))
		if !bytes.Equal(got, want) {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
}

func TestEmptyCollectionStaysArray(t *testing.T) {
	d := model.NewDay("2027-01-01", model.DefaultFamily())
	d.Events = []model.Event{{ID: "e1", Title: "X", Start: 60, End: 120, People: []model.PersonID{"papa"}}}
	regs := regsOf(t, indent(t, d))
	// удалили единственное событие
	for k, r := range regs {
		if k == "events/e1" {
			r.V, r.T = nil, 100
			regs[k] = r
		}
	}
	var back model.Day
	if err := json.Unmarshal(materialize(regs), &back); err != nil || back.Events == nil || len(back.Events) != 0 {
		t.Fatalf("%v %+v", err, back)
	}
	// а сам пустой массив при известной коллекции — не поле
	f, _, _ := flatten(materialize(regs), func(k string) bool { return k == "events" })
	if _, ok := f["events"]; ok {
		t.Fatal("пустая коллекция стала полем")
	}
}

func TestEscapedKeys(t *testing.T) {
	in := []byte(`{"a/b":1,"list":[{"id":"x/y%z","f/g":"v"}]}` + "\n")
	regs := regsOf(t, in)
	var got, want any
	json.Unmarshal(materialize(regs), &got)
	json.Unmarshal(in, &want)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%v != %v", got, want)
	}
}

// Любой порядок доставки правок даёт одно и то же состояние (сходимость CRDT).
func TestConvergence(t *testing.T) {
	keys := []string{"title", "start", "events/e1", "events/e1/title", "events/e1/start", "events/e2", "events/e2/end"}
	for seed := uint64(0); seed < 200; seed++ {
		r := rand.New(rand.NewPCG(seed, 1))
		var ops []Op
		used := map[TS]bool{} // метка (время, устройство) уникальна, как у настоящих часов
		for len(ops) < 30 {
			ts := TS{uint64(r.IntN(20)), fmt.Sprint(r.IntN(3))}
			if used[ts] {
				continue
			}
			used[ts] = true
			op := Op{D: "d", K: keys[r.IntN(len(keys))], T: ts.T, N: ts.N}
			if r.IntN(4) == 0 {
				op.X = true
			} else {
				op.V = json.RawMessage(fmt.Sprint(r.IntN(100)))
			}
			ops = append(ops, op)
		}
		var ref []byte
		for rep := 0; rep < 5; rep++ {
			regs := map[string]Reg{}
			perm := r.Perm(len(ops))
			for _, i := range perm {
				apply(regs, ops[i])
				if r.IntN(3) == 0 { // повторная доставка безвредна
					apply(regs, ops[i])
				}
			}
			b, _ := json.Marshal(regs)
			if ref == nil {
				ref = b
			} else if !bytes.Equal(ref, b) {
				t.Fatalf("seed %d: разошлось\n%s\n%s", seed, ref, b)
			}
		}
	}
}

func TestDiffOrder(t *testing.T) {
	base := map[string]json.RawMessage{}
	next, order, _ := flatten([]byte(`{"people":[{"id":"papa","name":"A"},{"id":"mama","name":"B"},{"id":"son","name":"C"}]}`), func(string) bool { return false })
	ch := diff(base, next, order)
	if ch[0].K != "people/papa" || ch[1].K != "people/mama" || ch[2].K != "people/son" {
		t.Fatalf("маркеры не в порядке документа: %+v", ch[:3])
	}
}

func TestCode(t *testing.T) {
	c := Code{URL: "https://example.org:8443", Pin: b64(make([]byte, 32)), Token: "tok-en"}.WithNewFamily()
	s := c.String()
	back, err := ParseCode(" " + s[:20] + "\n" + s[20:] + " ")
	if err != nil || back.String() != s || !bytes.Equal(back.Key, c.Key) {
		t.Fatalf("%v %q", err, back.String())
	}
	for _, bad := range []string{"", "http://x/#v=1", "https://x/#v=2", "https://x/#v=1&key=abc", "https://x/#v=1&pin=zz"} {
		if _, err := ParseCode(bad); err == nil {
			t.Errorf("%q: ожидалась ошибка", bad)
		}
	}
	k1, _ := derive(c.Key)
	k2, _ := derive(c.Key)
	blob, _ := k1.seal(batch{N: "a", Ops: []Op{{D: "x", K: "y", T: 1, N: "a"}}})
	if b, err := k2.open(blob); err != nil || b.Ops[0].K != "y" {
		t.Fatal(err)
	}
	blob[len(blob)-1] ^= 1
	if _, err := k2.open(blob); err == nil {
		t.Fatal("подделанный пакет расшифровался")
	}
	other, _ := derive(Code{}.WithNewFamily().Key)
	if other.space == k1.space {
		t.Fatal("одинаковые пространства у разных семей")
	}
}
