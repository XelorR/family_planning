// Package rtsync is real-time synchronization through a self-hosted server, in addition
// to Syncthing. The model is like Affine/Yjs Y.Map: every document (a day file, people.json,
// settings.json) is split into "key → value" registers, each with a hybrid logical clock
// (HLC) timestamp and a device. Merging is "the later timestamp wins", separately for every
// field, so edits of different fields of one event on two devices are both kept, and the
// delivery order does not affect the result (CRDT).
//
// The server sees only encrypted packets (AES-256-GCM; the family key never leaves the
// devices) and stores them as a log; the connection to it is TLS 1.3.
package rtsync

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// TS is a register version stamp: HLC (ms<<16 | counter) and the device to break ties.
type TS struct {
	T uint64
	N string
}

// After reports strictly later (total order: time, then device name).
func (a TS) After(b TS) bool { return a.T > b.T || a.T == b.T && a.N > b.N }

// Reg is a register in the document state. V == nil means deleted (the tombstone is kept
// so that an old edit cannot "resurrect" a deleted value).
type Reg struct {
	V json.RawMessage `json:"v,omitempty"`
	T uint64          `json:"t"`
	N string          `json:"n"`
}

func (r Reg) ts() TS { return TS{r.T, r.N} }

// Op is a single register edit.
type Op struct {
	D string          `json:"d"` // document: "days/2027-01-01.json"
	K string          `json:"k"` // register
	V json.RawMessage `json:"v,omitempty"`
	X bool            `json:"x,omitempty"` // deletion
	T uint64          `json:"t"`
	N string          `json:"n"`
}

// apply applies an edit to the registers; true if the state changed.
func apply(regs map[string]Reg, op Op) bool {
	cur, ok := regs[op.K]
	if ok && !(TS{op.T, op.N}).After(cur.ts()) {
		return false
	}
	r := Reg{T: op.T, N: op.N}
	if !op.X {
		r.V = op.V
	}
	regs[op.K] = r
	return true
}

// ---------------------------------------------------------------- keys

// Register key: "field" | "collection/id" (element marker) | "collection/id/field".
// "/" and "%" inside the parts are escaped.
func esc(s string) string {
	return strings.NewReplacer("%", "%25", "/", "%2F").Replace(s)
}

func unesc(s string) string {
	return strings.NewReplacer("%2F", "/", "%25", "%").Replace(s)
}

func splitKey(k string) []string {
	p := strings.Split(k, "/")
	for i := range p {
		p[i] = unesc(p[i])
	}
	return p
}

// ---------------------------------------------------------------- flattening

var errNotObject = errors.New("rtsync: document is not a JSON object")

// flatten splits a document into registers. An array of objects with unique string
// "id" values is a collection (day events, family members): every element yields a marker
// and one register per field. An empty array counts as a collection if isColl(key) holds, so
// "all events deleted" is not mistaken for an ordinary field.
//
// order lists the element markers in document order: new elements get timestamps
// in this order, so the member list is not re-sorted after a merge.
func flatten(content []byte, isColl func(string) bool) (regs map[string]json.RawMessage, order []string, err error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(content, &top); err != nil {
		return nil, nil, err
	}
	if top == nil {
		return nil, nil, errNotObject
	}
	keys := make([]string, 0, len(top))
	for k := range top {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]json.RawMessage, len(top)*4)
	for _, k := range keys {
		v := top[k]
		ek := esc(k)
		if elems, ok := collection(v); ok && (len(elems) > 0 || isColl(ek)) {
			for _, el := range elems {
				base := ek + "/" + esc(el.id)
				out[base] = json.RawMessage("true")
				order = append(order, base)
				for f, fv := range el.fields {
					out[base+"/"+esc(f)] = compact(fv)
				}
			}
			continue
		}
		out[ek] = compact(v)
	}
	return out, order, nil
}

type element struct {
	id     string
	fields map[string]json.RawMessage
}

func collection(v json.RawMessage) ([]element, bool) {
	var arr []json.RawMessage
	if json.Unmarshal(v, &arr) != nil || arr == nil {
		return nil, false
	}
	seen := map[string]bool{}
	out := make([]element, 0, len(arr))
	for _, raw := range arr {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil || obj == nil {
			return nil, false
		}
		var id string
		if json.Unmarshal(obj["id"], &id) != nil || id == "" || seen[id] {
			return nil, false
		}
		seen[id] = true
		delete(obj, "id")
		out = append(out, element{id, obj})
	}
	return out, true
}

func compact(v json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	if json.Compact(&b, v) != nil {
		return append(json.RawMessage(nil), v...)
	}
	return b.Bytes()
}

// ---------------------------------------------------------------- assembly

// Field order matches the program's structs: a merged file is byte-for-byte
// identical to what the program itself would write.
var fieldOrder = map[string]int{
	// day
	"schema": 1, "date": 2, "people": 3, "events": 4,
	// event
	"title": 10, "start": 11, "end": 12, "icon": 14, "travelBefore": 15, "travelAfter": 16,
	"help": 17, "note": 18, "backlog": 19, "template": 20,
	// member
	"name": 30, "archived": 31,
	// settings
	"dayStart": 40, "dayEnd": 41, "step": 42, "clock24": 43,
}

func sortFields(keys []string) {
	sort.Slice(keys, func(i, j int) bool {
		a, b := fieldOrder[keys[i]], fieldOrder[keys[j]]
		if a == 0 {
			a = 1 << 20
		}
		if b == 0 {
			b = 1 << 20
		}
		if a != b {
			return a < b
		}
		return keys[i] < keys[j]
	})
}

// Inside an event element, "people" is the event's member list (after "end").
var elemOrder = map[string]int{"people": 13}

func sortElemFields(keys []string) {
	sort.Slice(keys, func(i, j int) bool {
		rank := func(k string) int {
			if r, ok := elemOrder[k]; ok {
				return r
			}
			if r, ok := fieldOrder[k]; ok {
				return r
			}
			return 1 << 20
		}
		a, b := rank(keys[i]), rank(keys[j])
		if a != b {
			return a < b
		}
		return keys[i] < keys[j]
	})
}

// materialize assembles a document from registers (live values; collections in element
// creation order). The indentation matches json.MarshalIndent(v, "", "  ") + "\n".
func materialize(regs map[string]Reg) []byte {
	plain := map[string]json.RawMessage{}
	type el struct {
		ts     TS
		id     string
		live   bool
		fields map[string]json.RawMessage
	}
	colls := map[string]map[string]*el{}
	getEl := func(c, id string) *el {
		m := colls[c]
		if m == nil {
			m = map[string]*el{}
			colls[c] = m
		}
		e := m[id]
		if e == nil {
			e = &el{id: id, fields: map[string]json.RawMessage{}}
			m[id] = e
		}
		return e
	}
	for k, r := range regs {
		p := splitKey(k)
		switch len(p) {
		case 1:
			if r.V != nil {
				plain[p[0]] = r.V
			}
		case 2:
			e := getEl(p[0], p[1])
			e.ts, e.live = r.ts(), r.V != nil
		case 3:
			e := getEl(p[0], p[1])
			if r.V != nil {
				e.fields[p[2]] = r.V
			}
		}
	}
	top := map[string]json.RawMessage{}
	for k, v := range plain {
		top[k] = v
	}
	for c, m := range colls {
		var list []*el
		for _, e := range m {
			if e.live {
				list = append(list, e)
			}
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].ts != list[j].ts {
				return list[j].ts.After(list[i].ts)
			}
			return list[i].id < list[j].id
		})
		var b bytes.Buffer
		b.WriteByte('[')
		for i, e := range list {
			if i > 0 {
				b.WriteByte(',')
			}
			idj, _ := json.Marshal(e.id)
			b.WriteString(`{"id":`)
			b.Write(idj)
			keys := make([]string, 0, len(e.fields))
			for f := range e.fields {
				keys = append(keys, f)
			}
			sortElemFields(keys)
			for _, f := range keys {
				fj, _ := json.Marshal(f)
				b.WriteByte(',')
				b.Write(fj)
				b.WriteByte(':')
				b.Write(e.fields[f])
			}
			b.WriteByte('}')
		}
		b.WriteByte(']')
		top[c] = b.Bytes()
	}
	keys := make([]string, 0, len(top))
	for k := range top {
		keys = append(keys, k)
	}
	sortFields(keys)
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kj, _ := json.Marshal(k)
		b.Write(kj)
		b.WriteByte(':')
		b.Write(top[k])
	}
	b.WriteByte('}')
	var out bytes.Buffer
	if err := json.Indent(&out, b.Bytes(), "", "  "); err != nil {
		return nil
	}
	out.WriteByte('\n')
	return out.Bytes()
}

// live returns the visible register values (for comparison with the base).
func live(regs map[string]Reg) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(regs))
	for k, r := range regs {
		if r.V != nil {
			out[k] = r.V
		}
	}
	return out
}

func sameMap(a, b map[string]json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		w, ok := b[k]
		if !ok || !bytes.Equal(v, w) {
			return false
		}
	}
	return true
}

// change is a difference of next from base in a single register (V == nil means deleted).
type change struct {
	K string
	V json.RawMessage
}

// diff returns the differences of next from base. Element markers come first in document
// order (order), then the rest alphabetically: timestamps increase in this order.
func diff(base, next map[string]json.RawMessage, order []string) []change {
	changed := func(k string) bool {
		w, ok := base[k]
		return !ok || !bytes.Equal(next[k], w)
	}
	var out []change
	done := map[string]bool{}
	for _, k := range order {
		if _, ok := next[k]; ok && !done[k] && changed(k) {
			out = append(out, change{k, next[k]})
		}
		done[k] = true
	}
	var rest []change
	for k, v := range next {
		if !done[k] && changed(k) {
			rest = append(rest, change{k, v})
		}
	}
	for k := range base {
		if _, ok := next[k]; !ok {
			rest = append(rest, change{k, nil})
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		di, dj := strings.Count(rest[i].K, "/"), strings.Count(rest[j].K, "/")
		if di != dj {
			return di < dj
		}
		return rest[i].K < rest[j].K
	})
	return append(out, rest...)
}
