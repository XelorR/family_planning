// Package store gives access to the data folder: safe relative paths,
// atomic writes and detection of external changes (by polling, no dependencies).
//
// Polling is chosen over inotify/ReadDirectoryChangesW on purpose: it works the same
// on Linux, Windows and Android (where inotify over FUSE misses other apps'
// changes), and for a folder of ~1000 small files it costs a couple of milliseconds.
package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"familyplanner/internal/i18n"
)

// TmpPrefix is the prefix of atomic-write temp files. For Syncthing: (?d)~fp-*.tmp in .stignore.
const TmpPrefix = "~fp-"

// ErrBadPath is a path outside the data folder (a program bug or forged data).
var ErrBadPath = errors.New("invalid path")

// Store is the root of the data folder.
type Store struct{ Root string }

// Open checks that the folder exists and is writable.
func Open(root string) (*Store, error) {
	s, err := OpenFast(root)
	if err != nil {
		return nil, err
	}
	if err := s.Probe(); err != nil {
		return nil, err
	}
	return s, nil
}

// OpenFast only checks that it is a folder (one stat). For cold start: a probe
// write with fsync costs tens of milliseconds on a phone, so Probe does it in the background.
func OpenFast(root string) (*Store, error) {
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" || root == "." {
		return nil, errors.New(i18n.T("folder is not specified"))
	}
	st, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("folder is not accessible"), err)
	}
	if !st.IsDir() {
		return nil, errors.New(i18n.T("this is not a folder"))
	}
	return &Store{Root: root}, nil
}

// Probe checks write permission with a probe file.
func (s *Store) Probe() error {
	probe := filepath.Join(s.Root, ".fp-write-probe")
	if err := WriteFileAtomic(probe, []byte("ok")); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("no write permission"), err)
	}
	_ = os.Remove(probe)
	return nil
}

// Resolve turns a relative path like "days/2026-12-31.json" into an absolute one
// inside the root. Absolute paths, "..", "." and empty segments are rejected.
func (s *Store) Resolve(rel string) (string, error) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) || filepath.VolumeName(rel) != "" {
		return "", fmt.Errorf("%w: %q", ErrBadPath, rel)
	}
	parts := strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' })
	for _, p := range parts {
		if p == "." || p == ".." || strings.ContainsRune(p, 0) || strings.ContainsRune(p, ':') {
			return "", fmt.Errorf("%w: %q", ErrBadPath, rel)
		}
	}
	return filepath.Join(append([]string{s.Root}, parts...)...), nil
}

// Read returns the content, or (nil, false, nil) if the file does not exist.
func (s *Store) Read(rel string) ([]byte, bool, error) {
	p, err := s.Resolve(rel)
	if err != nil {
		return nil, false, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return b, err == nil, err
}

// Write writes a file atomically, creating intermediate folders.
func (s *Store) Write(rel string, data []byte) error {
	p, err := s.Resolve(rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return WriteFileAtomic(p, data)
}

// Entry is a folder listing item.
type Entry struct {
	Name  string
	Dir   bool
	Size  int64
	MTime time.Time
}

// List lists a folder (rel == "" is the root). A missing folder gives an empty list.
func (s *Store) List(rel string) ([]Entry, error) {
	dir := s.Root
	if rel != "" {
		var err error
		if dir, err = s.Resolve(rel); err != nil {
			return nil, err
		}
	}
	des, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		if strings.HasPrefix(de.Name(), TmpPrefix) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue // vanished between ReadDir and Info
		}
		out = append(out, Entry{Name: de.Name(), Dir: de.IsDir(), Size: info.Size(), MTime: info.ModTime()})
	}
	return out, nil
}

// WriteFileAtomic: temp file in the same folder → fsync → rename over the target.
// A reader sees either the old or the new version in full.
func WriteFileAtomic(path string, data []byte) error {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	f, err := os.CreateTemp(dir, TmpPrefix+base+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(tmp)
		return werr
	}
	for i := 0; ; i++ {
		err = os.Rename(tmp, path)
		// Windows: the file may be briefly held open by a sync client or an antivirus.
		if err == nil || runtime.GOOS != "windows" || i >= 6 {
			break
		}
		time.Sleep(time.Duration(40*(i+1)) * time.Millisecond)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if runtime.GOOS != "windows" {
		if d, err := os.Open(dir); err == nil { // persist the directory entry itself
			_ = d.Sync()
			d.Close()
		}
	}
	return nil
}

// Snapshot is a fingerprint of the folder (root and first-level subfolders) for change detection.
type Snapshot map[string]Stamp

type Stamp struct {
	Size  int64
	MTime int64
}

// Scan fingerprints the root and its immediate subfolders (except hidden ones).
func (s *Store) Scan() (Snapshot, error) {
	snap := Snapshot{}
	top, err := s.List("")
	if err != nil {
		return nil, err
	}
	for _, e := range top {
		if !e.Dir {
			snap[e.Name] = Stamp{e.Size, e.MTime.UnixNano()}
			continue
		}
		if strings.HasPrefix(e.Name, ".") {
			continue // .stfolder, .stversions and the like
		}
		sub, err := s.List(e.Name)
		if err != nil {
			continue
		}
		for _, f := range sub {
			if !f.Dir {
				snap[e.Name+"/"+f.Name] = Stamp{f.Size, f.MTime.UnixNano()}
			}
		}
	}
	return snap, nil
}

// Diff returns a sorted list of paths that appeared, disappeared or changed.
func Diff(old, cur Snapshot) []string {
	var out []string
	for k, v := range cur {
		if ov, ok := old[k]; !ok || ov != v {
			out = append(out, k)
		}
	}
	for k := range old {
		if _, ok := cur[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
