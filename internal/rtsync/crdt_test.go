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
	// marker timestamps follow document order, as in a real load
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

// A merged file is byte-for-byte identical to what the program writes itself;
// otherwise every sync would look like an edit to Syncthing.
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
	// the only event was deleted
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
	// and the empty array itself, for a known collection, is not a field
	f, _, _ := flatten(materialize(regs), func(k string) bool { return k == "events" })
	if _, ok := f["events"]; ok {
		t.Fatal("an empty collection became a field")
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

// Any delivery order of edits gives the same state (CRDT convergence).
func TestConvergence(t *testing.T) {
	keys := []string{"title", "start", "events/e1", "events/e1/title", "events/e1/start", "events/e2", "events/e2/end"}
	for seed := uint64(0); seed < 200; seed++ {
		r := rand.New(rand.NewPCG(seed, 1))
		var ops []Op
		used := map[TS]bool{} // the (time, device) stamp is unique, as with real clocks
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
				if r.IntN(3) == 0 { // redelivery is harmless
					apply(regs, ops[i])
				}
			}
			b, _ := json.Marshal(regs)
			if ref == nil {
				ref = b
			} else if !bytes.Equal(ref, b) {
				t.Fatalf("seed %d: diverged\n%s\n%s", seed, ref, b)
			}
		}
	}
}

func TestDiffOrder(t *testing.T) {
	base := map[string]json.RawMessage{}
	next, order, _ := flatten([]byte(`{"people":[{"id":"papa","name":"A"},{"id":"mama","name":"B"},{"id":"son","name":"C"}]}`), func(string) bool { return false })
	ch := diff(base, next, order)
	if ch[0].K != "people/papa" || ch[1].K != "people/mama" || ch[2].K != "people/son" {
		t.Fatalf("markers are not in document order: %+v", ch[:3])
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
			t.Errorf("%q: error expected", bad)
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
		t.Fatal("a forged packet was decrypted")
	}
	other, _ := derive(Code{}.WithNewFamily().Key)
	if other.space == k1.space {
		t.Fatal("different families got the same space")
	}
}
