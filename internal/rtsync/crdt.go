// Package rtsync — синхронизация в реальном времени через свой сервер, в дополнение
// к Syncthing. Модель как у Affine/Yjs Y.Map: каждый документ (файл дня, people.json,
// settings.json) раскладывается на регистры «ключ → значение», у каждого регистра —
// метка гибридных логических часов (HLC) и устройство. Слияние — «побеждает более
// поздняя метка» отдельно по каждому полю, поэтому правки разных полей одного события
// на двух устройствах обе сохраняются, а порядок доставки не влияет на результат (CRDT).
//
// Сервер видит только зашифрованные пакеты (AES-256-GCM, ключ семьи не покидает
// устройства) и хранит их журналом; соединение с ним — TLS 1.3.
package rtsync

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// TS — метка версии регистра: HLC (мс<<16 | счётчик) и устройство для равных меток.
type TS struct {
	T uint64
	N string
}

// After — строго позже (полный порядок: время, затем имя устройства).
func (a TS) After(b TS) bool { return a.T > b.T || a.T == b.T && a.N > b.N }

// Reg — регистр в состоянии документа. V == nil — удалён (надгробие хранится,
// чтобы старая правка не «воскресила» удалённое).
type Reg struct {
	V json.RawMessage `json:"v,omitempty"`
	T uint64          `json:"t"`
	N string          `json:"n"`
}

func (r Reg) ts() TS { return TS{r.T, r.N} }

// Op — одна правка регистра.
type Op struct {
	D string          `json:"d"` // документ: "days/2027-01-01.json"
	K string          `json:"k"` // регистр
	V json.RawMessage `json:"v,omitempty"`
	X bool            `json:"x,omitempty"` // удаление
	T uint64          `json:"t"`
	N string          `json:"n"`
}

// apply применяет правку к регистрам; true — состояние изменилось.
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

// ---------------------------------------------------------------- ключи

// Ключ регистра: "поле" | "коллекция/id" (маркер элемента) | "коллекция/id/поле".
// «/» и «%» внутри частей экранируются.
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

// ---------------------------------------------------------------- разложение

var errNotObject = errors.New("rtsync: document is not a JSON object")

// flatten раскладывает документ на регистры. Массив объектов с уникальными строковыми
// "id" — коллекция (события дня, участники семьи): каждый элемент даёт маркер и по
// регистру на поле. Пустой массив считается коллекцией, если isColl(ключ) — так
// «удалили все события» не путается с обычным полем.
//
// order — маркеры элементов в порядке документа: новые элементы получают метки
// в этом порядке, и после слияния список участников не пересортируется.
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

// ---------------------------------------------------------------- сборка

// Порядок полей — как в структурах программы: файл после слияния совпадает
// байт в байт с тем, что записала бы сама программа.
var fieldOrder = map[string]int{
	// день
	"schema": 1, "date": 2, "people": 3, "events": 4,
	// событие
	"title": 10, "start": 11, "end": 12, "icon": 14, "travelBefore": 15, "travelAfter": 16,
	"help": 17, "note": 18, "backlog": 19, "template": 20,
	// участник
	"name": 30, "archived": 31,
	// настройки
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

// Внутри элемента события «people» — список участников события (после "end").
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

// materialize собирает документ из регистров (живые значения; коллекции — по порядку
// создания элементов). Возвращает отступы как json.MarshalIndent(v, "", "  ") + "\n".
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

// live — видимые значения регистров (для сравнения с базой).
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

// change — отличие next от base по одному регистру (V == nil — удалён).
type change struct {
	K string
	V json.RawMessage
}

// diff — отличия next от base. Сначала маркеры элементов в порядке документа
// (order), затем остальное по алфавиту: метки идут по возрастанию в этом порядке.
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
