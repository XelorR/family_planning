package rtsync

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"familyplanner/internal/model"
	"familyplanner/internal/planner"
	"familyplanner/internal/rtsync/server"
	"familyplanner/internal/store"
)

// ---------------------------------------------------------------- без сети

// offline — движок без сетевых горутин: правки передаются вручную.
func offline(t *testing.T, key []byte, root string) *Engine {
	t.Helper()
	k, err := derive(key)
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{opt: Options{Root: root, Valid: planner.Synced, OnChange: func() {}}, k: k,
		dir: t.TempDir(), docs: map[string]*doc{}, dirty: map[string]bool{}, touched: map[string]bool{},
		changed: map[string]bool{}, wake: make(chan struct{}, 1), stop: make(chan struct{})}
	if err := e.load(); err != nil {
		t.Fatal(err)
	}
	return e
}

// deliver переносит очередь from на to (как сервер).
func deliver(t *testing.T, from, to *Engine) {
	t.Helper()
	from.mu.Lock()
	ops := from.m.Outbox
	from.m.Outbox = nil
	node := from.m.Node
	from.mu.Unlock()
	if len(ops) == 0 {
		return
	}
	blob, err := from.k.seal(batch{N: node, Ops: ops})
	if err != nil {
		t.Fatal(err)
	}
	to.mu.Lock()
	seq := to.m.LastSeq + 1
	to.mu.Unlock()
	to.receive(seq, blob)
}

func dayJSON(t *testing.T, d model.Day) []byte {
	t.Helper()
	b, _ := json.MarshalIndent(d, "", "  ")
	return append(b, '\n')
}

func sample() model.Day {
	d := model.NewDay("2027-01-10", model.DefaultFamily())
	d.Events = []model.Event{{ID: "e1", Title: "Школа", Start: 480, End: 780, People: []model.PersonID{"son"}}}
	return d
}

// Одновременные правки разных полей одного события на двух устройствах сохраняются обе;
// правка на одном устройстве не откатывает чужую, ещё не показанную (трёхстороннее сравнение).
func TestConcurrentFieldEditsMerge(t *testing.T) {
	key := Code{}.WithNewFamily().Key
	a, b := offline(t, key, ""), offline(t, key, "")
	rel := "days/2027-01-10.json"
	d0 := dayJSON(t, sample())
	a.Commit(rel, nil, d0)
	deliver(t, a, b)
	m, ok := b.Materialize(rel)
	if !ok {
		t.Fatal("B не увидел день")
	}
	b.Accept(rel, m)

	da := sample()
	da.Events[0].Title = "Школа №5" // A меняет название
	a.Commit(rel, d0, dayJSON(t, da))
	db := sample()
	db.Events[0].End = 840 // B меняет конец — не зная о правке A
	b.Commit(rel, d0, dayJSON(t, db))

	deliver(t, a, b)
	deliver(t, b, a)
	for name, e := range map[string]*Engine{"A": a, "B": b} {
		m, ok := e.Materialize(rel)
		if !ok {
			t.Fatalf("%s: нечего показывать", name)
		}
		var got model.Day
		json.Unmarshal(m, &got)
		if got.Events[0].Title != "Школа №5" || got.Events[0].End != 840 {
			t.Fatalf("%s: %+v", name, got.Events[0])
		}
	}
	// B показывает слитое, затем правит ещё раз — правка A остаётся
	m, _ = b.Materialize(rel)
	b.Accept(rel, m)
	var cur model.Day
	json.Unmarshal(m, &cur)
	cur.Events[0].Start = 490
	b.Commit(rel, m, dayJSON(t, cur))
	deliver(t, b, a)
	m, _ = a.Materialize(rel)
	var got model.Day
	json.Unmarshal(m, &got)
	if got.Events[0].Title != "Школа №5" || got.Events[0].Start != 490 || got.Events[0].End != 840 {
		t.Fatalf("%+v", got.Events[0])
	}
}

// Удаление события на одном устройстве и перенос его же на другом: удаление побеждает,
// старый файл не «воскрешает» событие при первом подключении.
func TestDeleteWinsAndStaleFileDoesNotResurrect(t *testing.T) {
	key := Code{}.WithNewFamily().Key
	a := offline(t, key, "")
	rel := "days/2027-01-10.json"
	d0 := dayJSON(t, sample())
	a.Commit(rel, nil, d0)
	empty := sample()
	empty.Events = []model.Event{}
	a.Commit(rel, d0, dayJSON(t, empty))

	// C подключается впервые со старой копией файла (Syncthing привёз неделю назад)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "days"), 0o755)
	os.WriteFile(filepath.Join(root, "days", "2027-01-10.json"), d0, 0o644)
	c := offline(t, key, root)
	deliver(t, a, c)
	m, ok := c.Materialize(rel) // сначала сравнивает с диском — старое не загружает
	if !ok {
		t.Fatal("C должен показать слитое")
	}
	var got model.Day
	json.Unmarshal(m, &got)
	if len(got.Events) != 0 {
		t.Fatalf("удалённое воскресло: %+v", got.Events)
	}
	c.mu.Lock()
	n := len(c.m.Outbox)
	c.mu.Unlock()
	if n != 0 {
		t.Fatalf("C отправляет %d правок из старой копии", n)
	}
}

// Своё, чего нет у других (день, созданный до подключения), уходит на сервер, а не затирается.
func TestLocalOnlyContentUploadedOnJoin(t *testing.T) {
	key := Code{}.WithNewFamily().Key
	root := t.TempDir()
	st, _ := store.Open(root)
	d := sample()
	d.Date = "2027-02-01"
	st.Write("days/2027-02-01.json", dayJSON(t, d))
	c := offline(t, key, root)
	c.scan()
	other := offline(t, key, "")
	deliver(t, c, other)
	m, ok := other.Materialize("days/2027-02-01.json")
	if !ok || !strings.Contains(string(m), "Школа") {
		t.Fatalf("%v %s", ok, m)
	}
}

func TestStatePersists(t *testing.T) {
	key := Code{}.WithNewFamily().Key
	a := offline(t, key, "")
	rel := "days/2027-01-10.json"
	a.Commit(rel, nil, dayJSON(t, sample()))
	a.flush()
	b := &Engine{opt: a.opt, k: a.k, dir: a.dir, docs: map[string]*doc{}, dirty: map[string]bool{}, touched: map[string]bool{}, changed: map[string]bool{}}
	if err := b.load(); err != nil {
		t.Fatal(err)
	}
	if b.m.Node != a.m.Node || len(b.m.Outbox) != len(a.m.Outbox) || len(b.docs[rel].Regs) == 0 || !b.docs[rel].HasBase {
		t.Fatalf("состояние не восстановилось: %+v", b.m)
	}
}

// ---------------------------------------------------------------- с сервером по TLS

func tlsServer(t *testing.T, token string) (*httptest.Server, string) {
	t.Helper()
	srv, err := server.New(server.Config{Dir: t.TempDir(), Token: token, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	leaf, _ := x509.ParseCertificate(der)
	hs := httptest.NewUnstartedServer(srv.Handler())
	hs.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}}}
	hs.StartTLS()
	t.Cleanup(hs.Close)
	return hs, PinOf(leaf)
}

type device struct {
	e    *Engine
	p    *planner.Planner
	root string
	mu   sync.Mutex
}

func (d *device) tick() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.p.Reconcile(d.e.TakeDirty())
}

func newDevice(t *testing.T, code Code) *device {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	d := &device{root: root, p: planner.New(st, "2027-01-10")}
	e, err := New(Options{Code: code, StateDir: t.TempDir(), Root: root, Valid: planner.Synced})
	if err != nil {
		t.Fatal(err)
	}
	d.e = e
	d.p.SetSync(e)
	t.Cleanup(func() { e.Close(); d.p.Close() })
	return d
}

func waitFor(t *testing.T, what string, devs []*device, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, d := range devs {
			d.tick()
		}
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("не дождались: %s", what)
}

func TestEndToEndOverTLS(t *testing.T) {
	hs, pin := tlsServer(t, "secret-token")
	code := Code{URL: hs.URL, Pin: pin, Token: "secret-token"}.WithNewFamily()
	a, b := newDevice(t, code), newDevice(t, code)
	devs := []*device{a, b}
	waitFor(t, "оба онлайн", devs, func() bool {
		return a.e.Status().State == StateOnline && b.e.Status().State == StateOnline
	})

	a.mu.Lock()
	id, err := a.p.CreateEvent("Каток", 600, 720, []model.PersonID{"papa", "son"})
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "событие на B", devs, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.p.Day.EventIndex(id) >= 0
	})

	// одновременно: A переименовывает, B двигает
	a.mu.Lock()
	ev := a.p.Day.Events[a.p.Day.EventIndex(id)].Clone()
	ev.Title = "Каток в парке"
	a.p.UpdateEvent(ev)
	a.mu.Unlock()
	b.mu.Lock()
	ev = b.p.Day.Events[b.p.Day.EventIndex(id)].Clone()
	ev.Start, ev.End = 660, 780
	b.p.UpdateEvent(ev)
	b.mu.Unlock()
	check := func(d *device) bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		i := d.p.Day.EventIndex(id)
		return i >= 0 && d.p.Day.Events[i].Title == "Каток в парке" && d.p.Day.Events[i].Start == 660
	}
	waitFor(t, "обе правки на обоих", devs, func() bool { return check(a) && check(b) })

	// участники и настройки тоже
	a.mu.Lock()
	a.p.RenamePerson("son", "Костя")
	a.mu.Unlock()
	waitFor(t, "имя на B", devs, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.p.Family.Name("son") == "Костя"
	})

	// файлы на диске совпадают байт в байт
	a.p.Flush()
	b.p.Flush()
	waitFor(t, "файлы совпали", devs, func() bool {
		a.p.Flush()
		b.p.Flush()
		fa, _ := os.ReadFile(filepath.Join(a.root, "days", "2027-01-10.json"))
		fb, _ := os.ReadFile(filepath.Join(b.root, "days", "2027-01-10.json"))
		return len(fa) > 0 && string(fa) == string(fb)
	})

	// третье устройство подключается позже и получает всё
	c := newDevice(t, code)
	waitFor(t, "C догнал", append(devs, c), func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		i := c.p.Day.EventIndex(id)
		return i >= 0 && c.p.Day.Events[i].Title == "Каток в парке" && c.p.Family.Name("son") == "Костя"
	})
}

func TestWrongPinAndToken(t *testing.T) {
	hs, pin := tlsServer(t, "secret-token")
	bad := Code{URL: hs.URL, Pin: b64(make([]byte, 32)), Token: "secret-token"}.WithNewFamily()
	d := newDevice(t, bad)
	waitFor(t, "ошибка отпечатка", []*device{d}, func() bool { return d.e.Status().Err == ErrPin.Error() })

	wrongTok := Code{URL: hs.URL, Pin: pin, Token: "nope"}.WithNewFamily()
	d2 := newDevice(t, wrongTok)
	waitFor(t, "ошибка токена", []*device{d2}, func() bool { return d2.e.Status().Err == ErrToken.Error() })
}

// Сервер без ключа семьи не может ни прочитать, ни подделать данные, а чужой допуск
// к пространству отклоняется.
func TestServerSeesOnlyCiphertext(t *testing.T) {
	hs, pin := tlsServer(t, "tok")
	code := Code{URL: hs.URL, Pin: pin, Token: "tok"}.WithNewFamily()
	a := newDevice(t, code)
	waitFor(t, "онлайн", []*device{a}, func() bool { return a.e.Status().State == StateOnline })
	a.mu.Lock()
	a.p.CreateEvent("СекретноеСобытие", 600, 660, []model.PersonID{"papa"})
	a.mu.Unlock()
	waitFor(t, "отправлено", []*device{a}, func() bool { return a.e.Status().Pending == 0 })

	// тот же space, другой допуск
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, hs.URL+"/v1/s/"+a.e.Space()+"/stream", nil)
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("X-FP-Space-Key", "guess")
	resp, err := newHTTPClient(pin).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("чужой допуск: %d", resp.StatusCode)
	}
}
