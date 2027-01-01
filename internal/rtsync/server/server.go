// Package server is the Family Planner sync server: it keeps a log of encrypted
// packets for every family and streams it to devices over SSE.
// The server cannot read the packets; only the devices hold the family key.
package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// Config holds limits and the storage location.
type Config struct {
	Dir           string // server data folder
	Token         string // device access token for the server
	MaxSpaces     int    // how many families can be created (0 means 100)
	MaxSpaceBytes int64  // size of a family log (0 means 256 MB)
	MaxBlob       int    // size of a single packet (0 means 1 MB)
	Logf          func(format string, args ...any)
}

type Server struct {
	cfg    Config
	mu     sync.Mutex
	spaces map[string]*space
}

type space struct {
	mu      sync.Mutex
	f       *os.File
	offsets []int64 // start of every record; seq = index + 1
	size    int64
	auth    [32]byte
	subs    map[chan struct{}]struct{}
}

var spaceRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

func New(cfg Config) (*Server, error) {
	if cfg.Token == "" {
		return nil, errors.New("server: empty token")
	}
	if cfg.MaxSpaces <= 0 {
		cfg.MaxSpaces = 100
	}
	if cfg.MaxSpaceBytes <= 0 {
		cfg.MaxSpaceBytes = 256 << 20
	}
	if cfg.MaxBlob <= 0 {
		cfg.MaxBlob = 1 << 20
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if err := os.MkdirAll(filepath.Join(cfg.Dir, "spaces"), 0o700); err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, spaces: map[string]*space{}}, nil
}

// Close closes the logs.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sp := range s.spaces {
		sp.mu.Lock()
		sp.f.Close()
		sp.mu.Unlock()
	}
}

// Handler returns the API v1 routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true,"api":1}`)
	})
	mux.HandleFunc("POST /v1/s/{space}/ops", s.post)
	mux.HandleFunc("GET /v1/s/{space}/stream", s.stream)
	return mux
}

func (s *Server) tokenOK(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	want := "Bearer " + s.cfg.Token
	return subtle.ConstantTimeCompare([]byte(h), []byte(want)) == 1
}

// open finds a family; the first request with its access creates it ("trust on first
// use"): the access is derived from the family key, which the server does not have.
func (s *Server) open(w http.ResponseWriter, r *http.Request) *space {
	if !s.tokenOK(r) {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return nil
	}
	id := r.PathValue("space")
	key := r.Header.Get("X-FP-Space-Key")
	if !spaceRe.MatchString(id) || key == "" || len(key) > 128 {
		http.Error(w, "bad space", http.StatusForbidden)
		return nil
	}
	sum := sha256.Sum256([]byte(key))
	s.mu.Lock()
	defer s.mu.Unlock()
	sp := s.spaces[id]
	if sp == nil {
		var err error
		sp, err = s.load(id, sum)
		if err != nil {
			s.cfg.Logf("space %s: %v", id[:8], err)
			code := http.StatusInternalServerError
			if errors.Is(err, errTooMany) {
				code = http.StatusInsufficientStorage
			}
			http.Error(w, "space unavailable", code)
			return nil
		}
		s.spaces[id] = sp
	}
	if subtle.ConstantTimeCompare(sum[:], sp.auth[:]) != 1 {
		http.Error(w, "bad space key", http.StatusForbidden)
		return nil
	}
	return sp
}

var errTooMany = errors.New("too many spaces")

func (s *Server) load(id string, auth [32]byte) (*space, error) {
	dir := filepath.Join(s.cfg.Dir, "spaces", id)
	authFile := filepath.Join(dir, "auth")
	b, err := os.ReadFile(authFile)
	switch {
	case err == nil:
		a, err := hex.DecodeString(string(b))
		if err != nil || len(a) != 32 {
			return nil, errors.New("damaged auth file")
		}
		copy(auth[:], a)
	case errors.Is(err, os.ErrNotExist):
		ents, _ := os.ReadDir(filepath.Join(s.cfg.Dir, "spaces"))
		if len(ents) >= s.cfg.MaxSpaces {
			return nil, errTooMany
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(authFile, []byte(hex.EncodeToString(auth[:])), 0o600); err != nil {
			return nil, err
		}
		s.cfg.Logf("new family space %s…", id[:8])
	default:
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "log"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	sp := &space{f: f, auth: auth, subs: map[chan struct{}]struct{}{}}
	// Record index; an unfinished tail (power loss) is truncated.
	var off int64
	var hdr [4]byte
	for {
		if _, err := f.ReadAt(hdr[:], off); err != nil {
			break
		}
		n := int64(binary.BigEndian.Uint32(hdr[:]))
		st, _ := f.Stat()
		if off+4+n > st.Size() {
			break
		}
		sp.offsets = append(sp.offsets, off)
		off += 4 + n
	}
	if err := f.Truncate(off); err != nil {
		f.Close()
		return nil, err
	}
	sp.size = off
	return sp, nil
}

func (s *Server) post(w http.ResponseWriter, r *http.Request) {
	sp := s.open(w, r)
	if sp == nil {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(s.cfg.MaxBlob)))
	if err != nil || len(body) == 0 {
		http.Error(w, "bad body", http.StatusRequestEntityTooLarge)
		return
	}
	sp.mu.Lock()
	if sp.size+4+int64(len(body)) > s.cfg.MaxSpaceBytes {
		sp.mu.Unlock()
		http.Error(w, "space full", http.StatusInsufficientStorage)
		return
	}
	rec := make([]byte, 4+len(body))
	binary.BigEndian.PutUint32(rec, uint32(len(body)))
	copy(rec[4:], body)
	if _, err := sp.f.WriteAt(rec, sp.size); err != nil {
		sp.mu.Unlock()
		http.Error(w, "write failed", http.StatusInternalServerError)
		return
	}
	if err := sp.f.Sync(); err != nil {
		sp.mu.Unlock()
		http.Error(w, "sync failed", http.StatusInternalServerError)
		return
	}
	sp.offsets = append(sp.offsets, sp.size)
	sp.size += int64(len(rec))
	seq := len(sp.offsets)
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	sp.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"seq":%d}`, seq)
}

// read returns records after seq after (at most limit bytes at a time).
func (sp *space) read(after int, limit int) (recs [][]byte, last int) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	total := 0
	for i := after; i < len(sp.offsets) && total < limit; i++ {
		off := sp.offsets[i]
		end := sp.size
		if i+1 < len(sp.offsets) {
			end = sp.offsets[i+1]
		}
		b := make([]byte, end-off)
		if _, err := sp.f.ReadAt(b, off); err != nil {
			break
		}
		recs = append(recs, b[4:])
		total += len(b)
		after = i + 1
	}
	return recs, after
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	sp := s.open(w, r)
	if sp == nil {
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	sp.mu.Lock()
	if after < 0 || after > len(sp.offsets) {
		after = 0 // the log is younger than the device remembers (server recreated): start over
	}
	ch := make(chan struct{}, 1)
	sp.subs[ch] = struct{}{}
	sp.mu.Unlock()
	defer func() {
		sp.mu.Lock()
		delete(sp.subs, ch)
		sp.mu.Unlock()
	}()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	w.WriteHeader(http.StatusOK)
	enc := base64.StdEncoding
	send := func() bool {
		for {
			recs, last := sp.read(after, 4<<20)
			if len(recs) == 0 {
				return true
			}
			for i, b := range recs {
				if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", after+i+1, enc.EncodeToString(b)); err != nil {
					return false
				}
			}
			after = last
			fl.Flush()
		}
	}
	if !send() {
		return
	}
	io.WriteString(w, "event: ready\ndata: "+strconv.Itoa(after)+"\n\n")
	fl.Flush()
	keep := time.NewTicker(20 * time.Second)
	defer keep.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			if !send() {
				return
			}
		case <-keep.C:
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}
