package rtsync

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"familyplanner/internal/store"
)

// Options configures the engine.
type Options struct {
	Code     Code
	StateDir string                // the program's private folder (not the synced data folder!)
	Root     string                // data folder: for the initial comparison with files
	Valid    func(rel string) bool // which documents to synchronize
	OnChange func()                // there is something to show (edits from other devices, status)
	Client   *http.Client          // for tests; nil means TLS 1.3 with the fingerprint from the code
}

// Connection states are translation keys.
const (
	StateConnecting = "Connecting…"
	StateOnline     = "Online"
	StateOffline    = "Offline — changes are queued and will be sent later"
	StateError      = "Error"
	StateStopped    = "Off"
)

// Status is for the status line in settings.
type Status struct {
	State   string
	Err     string // error text (a translation key or a network message)
	Pending int    // edits waiting to be sent
	Synced  time.Time
}

type doc struct {
	Regs    map[string]Reg             `json:"regs"`
	Base    map[string]json.RawMessage `json:"base,omitempty"`
	HasBase bool                       `json:"hasBase,omitempty"`
}

type meta struct {
	Node    string `json:"node"`
	HLC     uint64 `json:"hlc"`
	LastSeq uint64 `json:"lastSeq"`
	Outbox  []Op   `json:"outbox,omitempty"`
}

// Engine holds the CRDT state, merges edits and exchanges them with the server.
// Commit, Accept, Materialize and TakeDirty are called from the UI thread.
type Engine struct {
	opt  Options
	k    keys
	dir  string
	http *http.Client

	mu        sync.Mutex
	m         meta
	docs      map[string]*doc
	dirty     map[string]bool // show/write the merged result (Planner.Reconcile)
	touched   map[string]bool // the UI touched the document this session; the initial scan skips it
	changed   map[string]bool // persist the document state to disk
	metaDirty bool
	status    Status
	scanned   bool

	wake chan struct{}
	stop chan struct{}
	wg   sync.WaitGroup
}

// Space is the family's space name on the server (for the state folder and debugging).
func (e *Engine) Space() string { return e.k.space }

// New opens the state (or creates a new one) and starts exchanging with the server.
func New(opt Options) (*Engine, error) {
	if opt.Code.Key == nil {
		return nil, ErrCodeKey
	}
	k, err := derive(opt.Code.Key)
	if err != nil {
		return nil, err
	}
	if opt.Valid == nil {
		opt.Valid = func(string) bool { return true }
	}
	if opt.OnChange == nil {
		opt.OnChange = func() {}
	}
	e := &Engine{opt: opt, k: k, dir: filepath.Join(opt.StateDir, k.space),
		docs: map[string]*doc{}, dirty: map[string]bool{}, touched: map[string]bool{}, changed: map[string]bool{},
		wake: make(chan struct{}, 1), stop: make(chan struct{})}
	if err := e.load(); err != nil {
		return nil, err
	}
	e.http = opt.Client
	if e.http == nil {
		e.http = newHTTPClient(opt.Code.Pin)
	}
	e.status = Status{State: StateConnecting, Pending: len(e.m.Outbox)}
	e.wg.Add(2)
	go e.flushLoop()
	go e.netLoop()
	return e, nil
}

// Close stops the exchange and saves the state.
func (e *Engine) Close() {
	select {
	case <-e.stop:
		return
	default:
	}
	close(e.stop)
	e.wg.Wait()
	e.flush()
}

// Status is the current connection state.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.status
	s.Pending = len(e.m.Outbox)
	return s
}

func (e *Engine) setStatus(state, errText string) {
	e.mu.Lock()
	e.status.State, e.status.Err = state, errText
	if state == StateOnline {
		e.status.Synced = time.Now()
	}
	e.mu.Unlock()
	e.opt.OnChange()
}

// ---------------------------------------------------------------- on-disk state

func docFile(rel string) string { return url.PathEscape(rel) + ".json" }

func (e *Engine) load() error {
	if err := os.MkdirAll(filepath.Join(e.dir, "docs"), 0o700); err != nil {
		return err
	}
	if b, err := os.ReadFile(filepath.Join(e.dir, "meta.json")); err == nil {
		if err := json.Unmarshal(b, &e.m); err != nil {
			return errors.New("rtsync: sync state is damaged: " + err.Error())
		}
	}
	if e.m.Node == "" {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		e.m.Node = hex.EncodeToString(b[:])
		e.metaDirty = true
	}
	des, err := os.ReadDir(filepath.Join(e.dir, "docs"))
	if err != nil {
		return err
	}
	for _, de := range des {
		name, ok := strings.CutSuffix(de.Name(), ".json")
		if !ok || strings.HasPrefix(name, store.TmpPrefix) {
			continue
		}
		rel, err := url.PathUnescape(name)
		if err != nil || !e.opt.Valid(rel) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(e.dir, "docs", de.Name()))
		if err != nil {
			return err
		}
		d := &doc{}
		if err := json.Unmarshal(b, d); err != nil {
			continue // damaged document state: it will be fetched again from the server
		}
		if d.Regs == nil {
			d.Regs = map[string]Reg{}
		}
		e.docs[rel] = d
	}
	return nil
}

// flush saves the changed documents, then meta: if the process dies in between,
// lastSeq stays old and the edits simply arrive again (they are idempotent).
func (e *Engine) flush() {
	e.mu.Lock()
	type item struct {
		rel string
		b   []byte
	}
	var items []item
	for rel := range e.changed {
		if d := e.docs[rel]; d != nil {
			b, _ := json.Marshal(d)
			items = append(items, item{rel, b})
		}
	}
	e.changed = map[string]bool{}
	var mb []byte
	if e.metaDirty || len(items) > 0 {
		mb, _ = json.Marshal(e.m)
		e.metaDirty = false
	}
	e.mu.Unlock()
	failed := false
	for _, it := range items {
		if err := store.WriteFileAtomic(filepath.Join(e.dir, "docs", docFile(it.rel)), it.b); err != nil {
			failed = true
			e.mu.Lock()
			e.changed[it.rel] = true
			e.mu.Unlock()
		}
	}
	if mb != nil && !failed {
		if err := store.WriteFileAtomic(filepath.Join(e.dir, "meta.json"), mb); err != nil {
			e.mu.Lock()
			e.metaDirty = true
			e.mu.Unlock()
		}
	} else if mb != nil {
		e.mu.Lock()
		e.metaDirty = true
		e.mu.Unlock()
	}
}

func (e *Engine) flushLoop() {
	defer e.wg.Done()
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-t.C:
			e.flush()
		}
	}
}

// ---------------------------------------------------------------- UI edits

func (e *Engine) doc(rel string) *doc {
	d := e.docs[rel]
	if d == nil {
		d = &doc{Regs: map[string]Reg{}}
		e.docs[rel] = d
	}
	return d
}

func (d *doc) isColl(k string) bool {
	p := k + "/"
	for r := range d.Regs {
		if strings.HasPrefix(r, p) {
			return true
		}
	}
	for r := range d.Base {
		if strings.HasPrefix(r, p) {
			return true
		}
	}
	return false
}

func (e *Engine) tick() uint64 {
	now := uint64(time.Now().UnixMilli()) << 16
	if now > e.m.HLC {
		e.m.HLC = now
	} else {
		e.m.HLC++
	}
	return e.m.HLC
}

func (e *Engine) emit(rel string, d *doc, k string, v json.RawMessage) {
	op := Op{D: rel, K: k, V: v, X: v == nil, T: e.tick(), N: e.m.Node}
	apply(d.Regs, op)
	e.m.Outbox = append(e.m.Outbox, op)
	e.metaDirty = true
}

// Commit: document rel now looks like this (before is how the program saw it before the edit,
// nil if unknown). Differences from the base become edits; edits from other devices
// that are not in the base yet are not rolled back (three-way comparison).
func (e *Engine) Commit(rel string, before, after []byte) {
	if !e.opt.Valid(rel) {
		return
	}
	e.mu.Lock()
	notify := e.commitLocked(rel, before, after)
	e.touched[rel] = true
	e.mu.Unlock()
	e.kick()
	if notify {
		e.opt.OnChange()
	}
}

func (e *Engine) commitLocked(rel string, before, after []byte) (notify bool) {
	d := e.doc(rel)
	if !d.HasBase {
		// First time this document is seen: load what the shared state lacks. Matching fields
		// are not overwritten with a fresh timestamp, otherwise an old copy of the file (e.g.
		// delivered by Syncthing a week ago) would win over newer edits.
		seed := before
		if seed == nil {
			seed = after
		}
		base, order, err := flatten(seed, d.isColl)
		if err != nil {
			base, order = map[string]json.RawMessage{}, nil
		}
		for _, ch := range diff(nil, base, order) {
			if _, seen := d.Regs[ch.K]; !seen {
				e.emit(rel, d, ch.K, ch.V)
			}
		}
		d.Base, d.HasBase = base, true
	}
	next, order, err := flatten(after, d.isColl)
	if err != nil {
		return false // not a JSON object: leave it alone
	}
	for _, ch := range diff(d.Base, next, order) {
		e.emit(rel, d, ch.K, ch.V)
	}
	d.Base = next
	e.changed[rel] = true
	if !sameMap(live(d.Regs), d.Base) && !e.dirty[rel] {
		e.dirty[rel] = true
		return true
	}
	return false
}

// Accept: the merged content has been written and shown; it becomes the base.
func (e *Engine) Accept(rel string, content []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	d := e.doc(rel)
	base, _, err := flatten(content, d.isColl)
	if err != nil {
		return
	}
	d.Base, d.HasBase = base, true
	e.touched[rel], e.changed[rel] = true, true
	if sameMap(live(d.Regs), d.Base) {
		delete(e.dirty, rel)
	}
}

// Materialize returns the merged document state if it differs from the base.
// A document not seen here yet is first compared with the file on disk:
// local changes that others lack are sent to the server instead of being overwritten.
func (e *Engine) Materialize(rel string) ([]byte, bool) {
	e.mu.Lock()
	d := e.docs[rel]
	needDisk := d != nil && !d.HasBase
	e.mu.Unlock()
	if d == nil {
		return nil, false
	}
	var disk []byte
	if needDisk {
		if b, err := os.ReadFile(filepath.Join(e.opt.Root, filepath.FromSlash(rel))); err == nil && json.Valid(b) {
			disk = b
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !d.HasBase && disk != nil {
		e.commitLocked(rel, nil, disk)
		e.touched[rel] = true
		defer e.kick()
	}
	lv := live(d.Regs)
	if len(lv) == 0 || d.HasBase && sameMap(lv, d.Base) {
		delete(e.dirty, rel)
		return nil, false
	}
	return materialize(d.Regs), true
}

// TakeDirty returns the documents to show/write (Planner.Reconcile).
func (e *Engine) TakeDirty() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.dirty) == 0 {
		return nil
	}
	out := make([]string, 0, len(e.dirty))
	for rel := range e.dirty {
		out = append(out, rel)
	}
	sort.Strings(out)
	e.dirty = map[string]bool{}
	return out
}

func (e *Engine) kick() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// ---------------------------------------------------------------- edits from the server

func (e *Engine) receive(seq uint64, blob []byte) {
	b, err := e.k.open(blob)
	e.mu.Lock()
	notify := false
	if err == nil && b.N != e.m.Node {
		for _, op := range b.Ops {
			if op.K == "" || !e.opt.Valid(op.D) {
				continue
			}
			if op.T > e.m.HLC {
				e.m.HLC = op.T
			}
			d := e.doc(op.D)
			if apply(d.Regs, op) {
				e.changed[op.D] = true
				if !d.HasBase || !sameMap(live(d.Regs), d.Base) {
					if !e.dirty[op.D] {
						e.dirty[op.D] = true
						notify = true
					}
				}
			}
		}
	}
	if seq > e.m.LastSeq {
		e.m.LastSeq = seq
		e.metaDirty = true
	}
	e.mu.Unlock()
	if notify {
		e.opt.OnChange()
	}
}

// scan runs once after the first sync: file changes made while the program was
// closed (Syncthing, manual edits) and documents that do not exist here.
func (e *Engine) scan() {
	e.mu.Lock()
	if e.scanned {
		e.mu.Unlock()
		return
	}
	e.scanned = true
	e.mu.Unlock()
	if e.opt.Root != "" {
		for _, rel := range listDocs(e.opt.Root) {
			if !e.opt.Valid(rel) {
				continue
			}
			b, err := os.ReadFile(filepath.Join(e.opt.Root, filepath.FromSlash(rel)))
			if err != nil || !json.Valid(b) {
				continue
			}
			e.mu.Lock()
			if !e.touched[rel] {
				e.commitLocked(rel, nil, b)
			}
			e.mu.Unlock()
		}
	}
	e.mu.Lock()
	for rel, d := range e.docs {
		if lv := live(d.Regs); len(lv) > 0 && (!d.HasBase || !sameMap(lv, d.Base)) {
			e.dirty[rel] = true
		}
	}
	e.mu.Unlock()
	e.kick()
	e.opt.OnChange()
}

// listDocs returns *.json in the root and in first-level subfolders (like store.Scan).
func listDocs(root string) []string {
	var out []string
	top, _ := os.ReadDir(root)
	for _, de := range top {
		n := de.Name()
		if strings.HasPrefix(n, ".") || strings.HasPrefix(n, store.TmpPrefix) {
			continue
		}
		if !de.IsDir() {
			if strings.HasSuffix(n, ".json") {
				out = append(out, n)
			}
			continue
		}
		sub, _ := os.ReadDir(filepath.Join(root, n))
		for _, f := range sub {
			if !f.IsDir() && strings.HasSuffix(f.Name(), ".json") && !strings.HasPrefix(f.Name(), store.TmpPrefix) {
				out = append(out, n+"/"+f.Name())
			}
		}
	}
	return out
}
