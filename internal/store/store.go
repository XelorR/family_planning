// Package store — доступ к папке данных: безопасные относительные пути,
// атомарная запись и обнаружение внешних изменений (опросом, без зависимостей).
//
// Опрос выбран вместо inotify/ReadDirectoryChangesW сознательно: он одинаково
// работает на Linux, Windows и Android (где inotify через FUSE теряет чужие
// изменения), а для папки на ~1000 небольших файлов стоит пару миллисекунд.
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

// TmpPrefix — префикс временных файлов атомарной записи. Для Syncthing: (?d)~fp-*.tmp в .stignore.
const TmpPrefix = "~fp-"

// ErrBadPath — путь вне папки данных (ошибка программы или подделанные данные).
var ErrBadPath = errors.New("invalid path")

// Store — корень папки данных.
type Store struct{ Root string }

// Open проверяет, что папка существует и в неё можно писать.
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

// OpenFast — только проверка, что это папка (один stat). Для холодного старта:
// пробная запись с fsync на телефоне стоит десятки миллисекунд, её делает Probe в фоне.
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

// Probe проверяет право записи пробным файлом.
func (s *Store) Probe() error {
	probe := filepath.Join(s.Root, ".fp-write-probe")
	if err := WriteFileAtomic(probe, []byte("ok")); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("no write permission"), err)
	}
	_ = os.Remove(probe)
	return nil
}

// Resolve превращает относительный путь вида "days/2026-12-31.json" в абсолютный
// внутри корня. Абсолютные пути, "..", "." и пустые сегменты запрещены.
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

// Read возвращает содержимое или (nil, false, nil), если файла нет.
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

// Write записывает файл атомарно, создавая промежуточные папки.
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

// Entry — элемент списка папки.
type Entry struct {
	Name  string
	Dir   bool
	Size  int64
	MTime time.Time
}

// List перечисляет папку (rel == "" — корень). Нет папки — пустой список.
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
			continue // исчез между ReadDir и Info
		}
		out = append(out, Entry{Name: de.Name(), Dir: de.IsDir(), Size: info.Size(), MTime: info.ModTime()})
	}
	return out, nil
}

// WriteFileAtomic: временный файл в той же папке → fsync → rename поверх.
// Читатель видит либо старую, либо новую версию целиком.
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
		// Windows: файл может быть кратко открыт синхронизатором или антивирусом.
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
		if d, err := os.Open(dir); err == nil { // фиксируем саму запись в каталоге
			_ = d.Sync()
			d.Close()
		}
	}
	return nil
}

// Snapshot — отпечаток папки (корень и подпапки первого уровня) для обнаружения изменений.
type Snapshot map[string]Stamp

type Stamp struct {
	Size  int64
	MTime int64
}

// Scan снимает отпечаток корня и его непосредственных подпапок (кроме скрытых).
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
			continue // .stfolder, .stversions и т. п.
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

// Diff возвращает отсортированный список путей, которые появились, исчезли или изменились.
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
