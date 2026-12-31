package store

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestResolve(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	for _, ok := range []string{"a.json", "days/2026-12-31.json", `days\x.json`, "Семья/день.json"} {
		if _, err := s.Resolve(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "/etc/passwd", `\x`, "../x", "a/../../b", "a/./b", "C:/x", "a/c:b"} {
		if _, err := s.Resolve(bad); err == nil {
			t.Errorf("%q: ожидалась ошибка", bad)
		}
	}
}

func TestWriteReadListAtomic(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Read("days/none.json"); ok || err != nil {
		t.Fatalf("missing: ok=%v err=%v", ok, err)
	}
	if err := s.Write("days/2026-12-31.json", []byte(`{"ё":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("days/2026-12-31.json", []byte(`{"v":2}`)); err != nil {
		t.Fatal(err)
	}
	b, ok, err := s.Read("days/2026-12-31.json")
	if !ok || err != nil || string(b) != `{"v":2}` {
		t.Fatalf("read: %q %v %v", b, ok, err)
	}
	ents, _ := s.List("days")
	if len(ents) != 1 || ents[0].Name != "2026-12-31.json" {
		t.Fatalf("list: %+v", ents)
	}
	all, _ := os.ReadDir(filepath.Join(root, "days"))
	for _, e := range all {
		if strings.HasPrefix(e.Name(), TmpPrefix) {
			t.Fatalf("остался временный файл %s", e.Name())
		}
	}
	if ents, err := s.List("nope"); err != nil || len(ents) != 0 {
		t.Fatalf("list missing: %v %v", ents, err)
	}
}

// Параллельный читатель никогда не должен увидеть частично записанный файл.
func TestAtomicUnderConcurrentReads(t *testing.T) {
	s, _ := Open(t.TempDir())
	a := []byte(strings.Repeat("A", 1<<20))
	b := []byte(strings.Repeat("B", 1<<20))
	_ = s.Write("x.json", a)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var bad int
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			got, _, _ := s.Read("x.json")
			if len(got) != len(a) || got[0] != got[len(got)-1] {
				bad++
			}
		}
	}()
	for i := 0; i < 60; i++ {
		if i%2 == 0 {
			_ = s.Write("x.json", b)
		} else {
			_ = s.Write("x.json", a)
		}
	}
	close(stop)
	wg.Wait()
	if bad > 0 {
		t.Fatalf("читатель %d раз видел частичный файл", bad)
	}
}

func TestScanDiff(t *testing.T) {
	root := t.TempDir()
	s, _ := Open(root)
	_ = s.Write("days/a.json", []byte("1"))
	_ = os.MkdirAll(filepath.Join(root, ".stversions"), 0o755)
	s0, _ := s.Scan()
	_ = os.WriteFile(filepath.Join(root, "days", "b.json"), []byte("2"), 0o644)
	later := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(filepath.Join(root, "days", "a.json"), later, later)
	_ = os.WriteFile(filepath.Join(root, ".stversions", "x"), []byte("3"), 0o644)
	s1, _ := s.Scan()
	if got := strings.Join(Diff(s0, s1), ","); got != "days/a.json,days/b.json" {
		t.Fatalf("diff = %s", got)
	}
	_ = os.Remove(filepath.Join(root, "days", "b.json"))
	s2, _ := s.Scan()
	if got := strings.Join(Diff(s1, s2), ","); got != "days/b.json" {
		t.Fatalf("diff after delete = %s", got)
	}
}

func BenchmarkScanYear(b *testing.B) {
	s, _ := Open(b.TempDir())
	for i := 0; i < 365; i++ {
		_ = s.Write("days/"+time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format("2006-01-02")+".json", []byte("{}"))
	}
	for i := 0; i < 200; i++ {
		_ = s.Write("backlog/"+time.Unix(int64(i), 0).Format("150405")+".json", []byte("{}"))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = s.Scan()
	}
}
