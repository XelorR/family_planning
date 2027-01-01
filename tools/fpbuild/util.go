package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ---------------------------------------------------------------- output

var color = os.Getenv("NO_COLOR") == "" && isTerminal(os.Stderr)

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func paint(code, s string) string {
	if !color {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

// stepOut is where the current step writes (console + build/logs/<step>.log).
var stepOut io.Writer = os.Stderr

func logf(format string, a ...any) {
	fmt.Fprintf(stepOut, "%s %s\n", paint("1", "==>"), fmt.Sprintf(format, a...))
}
func warnf(format string, a ...any) {
	fmt.Fprintf(stepOut, "%s %s\n", paint("33", "[!]"), fmt.Sprintf(format, a...))
}

// stepError is a clear reason for a step failure (shown in the summary table).
type stepError struct{ msg string }

func (e stepError) Error() string { return e.msg }

func fail(format string, a ...any) error { return stepError{fmt.Sprintf(format, a...)} }

// skipError: the step is impossible on this machine (not an error in --all mode).
type skipError struct{ msg string }

func (e skipError) Error() string { return e.msg }

func skip(format string, a ...any) error { return skipError{fmt.Sprintf(format, a...)} }

// ---------------------------------------------------------------- commands

type cmdOpt struct {
	dir string
	env []string
	out io.Writer // nil — stepOut
}

// run starts a program with its output going to the step log. The error includes the command.
func run(o cmdOpt, name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Dir = o.dir
	c.Env = append(os.Environ(), o.env...)
	w := o.out
	if w == nil {
		w = stepOut
	}
	c.Stdout, c.Stderr = w, w
	if err := c.Run(); err != nil {
		return fail("%s %s: %v", filepath.Base(name), strings.Join(shortArgs(args), " "), err)
	}
	return nil
}

func shortArgs(a []string) []string {
	if len(a) > 6 {
		return append(append([]string{}, a[:6]...), "…")
	}
	return a
}

// output returns the command's stdout (stderr goes to the log).
func output(o cmdOpt, name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Dir = o.dir
	c.Env = append(os.Environ(), o.env...)
	c.Stderr = stepOut
	b, err := c.Output()
	return strings.TrimSpace(string(b)), err
}

func lookPath(name string) bool { _, err := exec.LookPath(name); return err == nil }

// exe appends .exe/.bat on Windows.
func exe(p string) string {
	if runtime.GOOS == "windows" {
		return p + ".exe"
	}
	return p
}
func bat(p string) string {
	if runtime.GOOS == "windows" {
		return p + ".bat"
	}
	return p
}

// ---------------------------------------------------------------- tools.lock
// Line format: name|version|URL|sha256. An empty sha256 means "not pinned yet".

type lockEntry struct{ Name, Version, URL, SHA string }

type lockFile struct {
	path  string
	lines []string
}

func readLock(path string) (*lockFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return &lockFile{path: path, lines: strings.Split(strings.TrimRight(string(b), "\n"), "\n")}, nil
}

func (l *lockFile) get(name string) (lockEntry, bool) {
	for _, ln := range l.lines {
		if strings.HasPrefix(strings.TrimSpace(ln), "#") {
			continue
		}
		f := strings.Split(strings.TrimRight(ln, "\r"), "|")
		if len(f) >= 4 && f[0] == name {
			return lockEntry{f[0], f[1], f[2], f[3]}, true
		}
	}
	return lockEntry{}, false
}

func (l *lockFile) must(name string) (lockEntry, error) {
	e, ok := l.get(name)
	if !ok {
		return e, fail("tools.lock has no entry %q", name)
	}
	return e, nil
}

func (l *lockFile) set(name string, field int, value string) error {
	for i, ln := range l.lines {
		if strings.HasPrefix(strings.TrimSpace(ln), "#") {
			continue
		}
		f := strings.Split(strings.TrimRight(ln, "\r"), "|")
		if len(f) >= 4 && f[0] == name {
			f[field] = value
			l.lines[i] = strings.Join(f, "|")
			tmp := l.path + ".tmp"
			if err := os.WriteFile(tmp, []byte(strings.Join(l.lines, "\n")+"\n"), 0o644); err != nil {
				return err
			}
			return os.Rename(tmp, l.path)
		}
	}
	return fail("tools.lock has no entry %q", name)
}

// ---------------------------------------------------------------- downloads

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var httpClient = &http.Client{Timeout: 30 * time.Minute}

func download(url, dst string) error {
	resp, err := httpClient.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	pr := &progress{total: resp.ContentLength, name: filepath.Base(dst)}
	_, err = io.Copy(f, io.TeeReader(resp.Body, pr))
	pr.done()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

type progress struct {
	total, n int64
	last     time.Time
	name     string
}

func (p *progress) Write(b []byte) (int, error) {
	p.n += int64(len(b))
	if time.Since(p.last) > time.Second && isTerminal(os.Stderr) {
		p.last = time.Now()
		if p.total > 0 {
			fmt.Fprintf(os.Stderr, "\r    %s: %d%% (%d MB)", p.name, p.n*100/p.total, p.n>>20)
		} else {
			fmt.Fprintf(os.Stderr, "\r    %s: %d MB", p.name, p.n>>20)
		}
	}
	return len(b), nil
}
func (p *progress) done() {
	if !p.last.IsZero() {
		fmt.Fprintln(os.Stderr)
	}
}

func httpText(url string) (string, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	return string(b), err
}

// officialSHA returns the sha256 from the vendor's machine-readable list (without downloading the file).
func officialSHA(name, url string) (string, error) {
	file := url[strings.LastIndexByte(url, '/')+1:]
	switch {
	case strings.HasPrefix(name, "go-"):
		txt, err := httpText("https://go.dev/dl/?mode=json&include=all")
		if err != nil {
			return "", err
		}
		var rel []struct {
			Files []struct{ Filename, Sha256 string } `json:"files"`
		}
		if err := json.Unmarshal([]byte(txt), &rel); err != nil {
			return "", err
		}
		for _, r := range rel {
			for _, f := range r.Files {
				if f.Filename == file {
					return f.Sha256, nil
				}
			}
		}
		return "", errors.New(file + " is not in the go.dev list")
	case strings.HasPrefix(name, "jdk-"):
		txt, err := httpText(url + ".sha256.txt")
		if err != nil {
			return "", err
		}
		if f := strings.Fields(txt); len(f) > 0 {
			return f[0], nil
		}
	}
	return "", errors.New("no official list")
}

// fetch downloads a file from tools.lock and verifies its sha256. An unpinned file
// is downloaded only with --pin: the sha256 is checked against the official list if there
// is one, and written to tools.lock.
func (b *Build) fetch(name string) (string, error) {
	e, err := b.lock.must(name)
	if err != nil {
		return "", err
	}
	dl := filepath.Join(b.Tools, "downloads")
	os.MkdirAll(dl, 0o755)
	file := filepath.Join(dl, e.URL[strings.LastIndexByte(e.URL, '/')+1:])
	if e.SHA != "" {
		if got, err := sha256File(file); err == nil && got == e.SHA {
			return file, nil
		}
	} else if !b.O.Pin {
		return "", fail("no sha256 pinned in tools.lock for %q. Run once: ./build.sh --pin (on Windows: build.cmd --pin)", name)
	}
	logf("Downloading %s: %s", name, e.URL)
	part := file + ".part"
	os.Remove(part)
	if err := download(e.URL, part); err != nil {
		os.Remove(part)
		return "", fail("could not download %s: %v", e.URL, err)
	}
	got, err := sha256File(part)
	if err != nil {
		return "", err
	}
	if e.SHA != "" {
		if got != e.SHA {
			os.Remove(part)
			return "", fail("sha256 of %s does not match: expected %s, got %s. The file was deleted.", name, e.SHA, got)
		}
	} else {
		if off, err := officialSHA(name, e.URL); err == nil {
			if off != got {
				os.Remove(part)
				return "", fail("sha256 of %s does not match the official one (%s ≠ %s)", name, off, got)
			}
			logf("sha256 of %s matches the vendor's official list", name)
		} else {
			warnf("There is no machine-readable official sha256 for %s. Check it manually against the download page: %s", name, got)
		}
		if err := b.lock.set(name, 3, got); err != nil {
			return "", err
		}
		logf("Pinned in tools.lock: %s %s", name, got)
	}
	if err := os.Rename(part, file); err != nil {
		return "", err
	}
	return file, nil
}

// ---------------------------------------------------------------- archives

// extract unpacks a .tar.gz or .zip into dst, dropping the first strip path components.
func extract(archive, dst string, strip int) error {
	os.MkdirAll(dst, 0o755)
	target := func(name string) (string, bool) {
		parts := strings.Split(strings.Trim(filepath.ToSlash(name), "/"), "/")
		if len(parts) <= strip {
			return "", false
		}
		rel := filepath.Join(parts[strip:]...)
		p := filepath.Join(dst, rel)
		if !strings.HasPrefix(p, filepath.Clean(dst)+string(os.PathSeparator)) {
			return "", false // protection against "../"
		}
		return p, true
	}
	isZip := false
	switch strings.ToLower(filepath.Ext(archive)) {
	case ".zip", ".aar", ".jar":
		isZip = true
	default:
		if h, err := os.Open(archive); err == nil {
			var magic [4]byte
			n, _ := h.Read(magic[:])
			h.Close()
			isZip = n >= 2 && magic[0] == 'P' && magic[1] == 'K'
		}
	}
	if isZip {
		zr, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer zr.Close()
		for _, f := range zr.File {
			p, ok := target(f.Name)
			if !ok {
				continue
			}
			if f.FileInfo().IsDir() {
				os.MkdirAll(p, 0o755)
				continue
			}
			os.MkdirAll(filepath.Dir(p), 0o755)
			rc, err := f.Open()
			if err != nil {
				return err
			}
			mode := f.Mode().Perm()
			if mode == 0 {
				mode = 0o644
			}
			err = writeFile(p, rc, mode|0o200)
			rc.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		p, ok := target(h.Name)
		if !ok {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			os.MkdirAll(p, 0o755)
		case tar.TypeReg:
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := writeFile(p, tr, os.FileMode(h.Mode).Perm()|0o200); err != nil {
				return err
			}
		case tar.TypeSymlink:
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.Remove(p)
			if err := os.Symlink(h.Linkname, p); err != nil && runtime.GOOS != "windows" {
				return err
			}
		}
	}
}

func writeFile(p string, r io.Reader, mode os.FileMode) error {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	os.MkdirAll(filepath.Dir(dst), 0o755)
	return writeFile(dst, in, mode)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		t := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(t, 0o755)
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(p, t, st.Mode().Perm())
	})
}

// sourceEpoch is the time for reproducible archives (SOURCE_DATE_EPOCH or 2020-01-01).
func sourceEpoch() time.Time {
	if v := os.Getenv("SOURCE_DATE_EPOCH"); v != "" {
		var n int64
		if _, err := fmt.Sscan(v, &n); err == nil {
			return time.Unix(n, 0).UTC()
		}
	}
	return time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
}

func runInteractive(env []string, name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Env = append(os.Environ(), env...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stderr, os.Stderr
	return c.Run()
}

func runWithInput(env []string, input, name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Env = append(os.Environ(), env...)
	c.Stdin = strings.NewReader(input)
	c.Stdout, c.Stderr = io.Discard, stepOut
	return c.Run()
}

func copyAll(w io.Writer, r io.Reader) (int64, error) { return io.Copy(w, r) }

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func randRead(b []byte) (int, error) { return cryptorand.Read(b) }

func hexString(b []byte) string { return hex.EncodeToString(b) }

func defaultSigningDir() string {
	if runtime.GOOS == "windows" {
		if d := os.Getenv("APPDATA"); d != "" {
			return filepath.Join(d, "family-planner-signing")
		}
	}
	if runtime.GOOS == "darwin" {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, "Library", "Application Support", "family-planner-signing")
	}
	d := os.Getenv("XDG_DATA_HOME")
	if d == "" {
		h, _ := os.UserHomeDir()
		d = filepath.Join(h, ".local", "share")
	}
	return filepath.Join(d, "family-planner-signing")
}
