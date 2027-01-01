package server

import (
	"bufio"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const spaceID = "0123456789abcdef0123456789abcdef"

func req(t *testing.T, h http.Handler, method, path, key string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer tok")
	r.Header.Set("X-FP-Space-Key", key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// stream reads the stream up to "ready" and returns the record ids.
func stream(t *testing.T, srv *httptest.Server, after string) []string {
	t.Helper()
	r, _ := http.NewRequest("GET", srv.URL+"/v1/s/"+spaceID+"/stream?after="+after, nil)
	r.Header.Set("Authorization", "Bearer tok")
	r.Header.Set("X-FP-Space-Key", "k1")
	resp, err := srv.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ids []string
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "id: ") {
			ids = append(ids, l[4:])
		}
		if l == "event: ready" {
			break
		}
	}
	return ids
}

func TestLogSurvivesRestartAndTornTail(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(Config{Dir: dir, Token: "tok", Logf: t.Logf})
	h := s.Handler()
	for i := 0; i < 3; i++ {
		if w := req(t, h, "POST", "/v1/s/"+spaceID+"/ops", "k1", []byte{byte(i), 1, 2}); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if w := req(t, h, "POST", "/v1/s/"+spaceID+"/ops", "other", []byte{1}); w.Code != http.StatusForbidden {
		t.Fatal("foreign access accepted")
	}
	if w := req(t, h, "POST", "/v1/s/BAD/ops", "k1", []byte{1}); w.Code != http.StatusForbidden {
		t.Fatal("bad space name accepted")
	}
	s.Close()
	// torn write: the length is present, the data is not
	f, _ := os.OpenFile(filepath.Join(dir, "spaces", spaceID, "log"), os.O_APPEND|os.O_WRONLY, 0)
	f.Write([]byte{0, 0, 0, 50, 1, 2})
	f.Close()

	s2, _ := New(Config{Dir: dir, Token: "tok", Logf: t.Logf})
	defer s2.Close()
	hs := httptest.NewServer(s2.Handler())
	defer hs.Close()
	if ids := stream(t, hs, "0"); strings.Join(ids, ",") != "1,2,3" {
		t.Fatalf("after restart: %v", ids)
	}
	if ids := stream(t, hs, "2"); strings.Join(ids, ",") != "3" {
		t.Fatalf("after=2: %v", ids)
	}
	if ids := stream(t, hs, "99"); len(ids) != 3 { // the device remembers more than exists: start over
		t.Fatalf("after=99: %v", ids)
	}
	w := req(t, s2.Handler(), "POST", "/v1/s/"+spaceID+"/ops", "k1", []byte{9})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"seq":4`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestLimits(t *testing.T) {
	s, _ := New(Config{Dir: t.TempDir(), Token: "tok", MaxBlob: 10, MaxSpaceBytes: 30, MaxSpaces: 1, Logf: t.Logf})
	defer s.Close()
	h := s.Handler()
	if w := req(t, h, "POST", "/v1/s/"+spaceID+"/ops", "k1", make([]byte, 11)); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatal("large packet accepted", w.Code)
	}
	for i := 0; i < 2; i++ {
		req(t, h, "POST", "/v1/s/"+spaceID+"/ops", "k1", make([]byte, 10))
	}
	if w := req(t, h, "POST", "/v1/s/"+spaceID+"/ops", "k1", make([]byte, 10)); w.Code != http.StatusInsufficientStorage {
		t.Fatal("overflow not detected", w.Code)
	}
	if w := req(t, h, "POST", "/v1/s/ffffffffffffffffffffffffffffffff/ops", "k1", []byte{1}); w.Code != http.StatusInsufficientStorage {
		t.Fatal("family limit did not apply", w.Code)
	}
	r := httptest.NewRequest("GET", "/v1/s/"+spaceID+"/stream", nil)
	r.Header.Set("Authorization", "Bearer wrong")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatal("wrong token accepted")
	}
	_ = time.Second
}
