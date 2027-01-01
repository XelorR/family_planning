// Family Planner: the day grid, printing, synchronization. Built with Gio.
package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"familyplanner/internal/i18n"
	"familyplanner/internal/model"
	"familyplanner/internal/planner"
	"familyplanner/internal/procstart"
	"familyplanner/internal/store"
)

var version = "dev" // -ldflags "-X main.version=..."

func main() {
	cfg := loadConfig()
	i18n.Set(i18n.Lang(cfg.Lang))
	go func() {
		w := new(app.Window)
		w.Option(app.Title(i18n.T("Family Planner")), app.Size(unit.Dp(1200), unit.Dp(820)))
		if err := run(w, cfg); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run(w *app.Window, cfg config) error {
	a := newAppUI(w, cfg)
	defer a.close()
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			// Android 15+ draws under the system bars (edge-to-edge), so we apply the insets ourselves.
			layout.Inset{Top: e.Insets.Top, Bottom: e.Insets.Bottom, Left: e.Insets.Left, Right: e.Insets.Right}.Layout(gtx, a.Layout)
			e.Frame(gtx.Ops)
			if a.firstFrame == 0 {
				a.firstFrame = time.Since(a.started)
			}
		}
	}
}

// ---------------------------------------------------------------- local settings

// config is stored on the device (not synced): the data folder, the grid view,
// the language and the real-time sync code (it contains the family key, treat it as a password).
type config struct {
	DataDir    string `json:"dataDir"`
	Transposed bool   `json:"transposed"`
	// PrintLandscape is the last chosen sheet orientation.
	PrintLandscape bool `json:"printLandscape,omitempty"`
	// Lang: "" follows the system, "en", "ru".
	Lang string `json:"lang,omitempty"`
	// SyncCode is the family code for real-time sync ("" means disabled).
	SyncCode string `json:"syncCode,omitempty"`
}

func appDir() string {
	dir, err := app.DataDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "family-planner")
}

func configPath() string {
	if d := appDir(); d != "" {
		return filepath.Join(d, "config.json")
	}
	return ""
}

// privateDataDir is the data folder inside the app: used when no folder is chosen but
// server sync is enabled, and always in the Google Play build.
func privateDataDir() string {
	if d := appDir(); d != "" {
		return filepath.Join(d, "data")
	}
	return ""
}

func loadConfig() config {
	var c config
	if p := configPath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &c)
		}
	}
	return c
}

func (c config) save() {
	p := configPath()
	if p == "" {
		return
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if os.MkdirAll(filepath.Dir(p), 0o700) == nil {
		_ = store.WriteFileAtomic(p, b)
	}
}

// ---------------------------------------------------------------- folder polling

// watcher compares the folder fingerprint every 2 s and reports changed files.
type watcher struct {
	mu    sync.Mutex
	paths []string
	stop  chan struct{}
}

func startWatcher(st *store.Store, w *app.Window) *watcher {
	wt := &watcher{stop: make(chan struct{})}
	go func() {
		prev, _ := st.Scan()
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-wt.stop:
				return
			case <-t.C:
			}
			cur, err := st.Scan()
			if err != nil {
				continue
			}
			if d := store.Diff(prev, cur); len(d) > 0 {
				wt.mu.Lock()
				wt.paths = append(wt.paths, d...)
				wt.mu.Unlock()
				w.Invalidate()
			}
			prev = cur
		}
	}()
	return wt
}

func (wt *watcher) take() []string {
	if wt == nil {
		return nil
	}
	wt.mu.Lock()
	defer wt.mu.Unlock()
	p := wt.paths
	wt.paths = nil
	return p
}

func (wt *watcher) close() {
	if wt != nil {
		close(wt.stop)
	}
}

// ---------------------------------------------------------------- state

func newTheme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	th.Palette.Fg, th.Palette.Bg = colText, colWhite
	th.Palette.ContrastBg, th.Palette.ContrastFg = colBrand80, colWhite
	th.TextSize = 14
	return th
}

func today() string { return time.Now().Format(model.DateLayout) }

func newAppUI(w *app.Window, cfg config) *appUI {
	if h := systemLocaleHint(); h != "" { // Android: ask Java for the system language once it is ready
		i18n.SetSystemLocale(h)
		i18n.Set(i18n.Lang(cfg.Lang))
		w.Option(app.Title(i18n.T("Family Planner")))
	}
	a := &appUI{w: w, th: newTheme(), grid: newGridView(), cfg: cfg}
	a.started, a.startFromOS = procstart.Time()
	a.initWidgets()
	dir := a.cfg.DataDir
	if dir == "" && (playFlavor || a.cfg.SyncCode != "") {
		dir = privateDataDir()
		_ = os.MkdirAll(dir, 0o700)
	}
	var st *store.Store
	if dir != "" {
		// stat only: the calendar shows immediately, the probe write happens in the background.
		var err error
		if st, err = store.OpenFast(dir); err != nil {
			a.folderStatus = err.Error()
		} else {
			go func() {
				if err := st.Probe(); err != nil {
					a.asyncFlash(err.Error())
				}
			}()
		}
	}
	a.openStore(st, today())
	return a
}

// openStore switches the data folder (nil means in-memory mode) and restarts
// server synchronization if it is enabled.
func (a *appUI) openStore(st *store.Store, date string) {
	a.stopSync()
	if a.pl != nil {
		a.pl.Close()
	}
	a.watch.close()
	a.watch = nil
	a.pl = planner.New(st, date)
	if st != nil {
		a.watch = startWatcher(st, a.w)
		a.folderStatus = ""
		if a.cfg.SyncCode != "" {
			a.startSync(a.cfg.SyncCode)
		}
	}
	a.dayOpened = true
	a.selected = ""
}

func (a *appUI) close() {
	a.stopSync()
	a.pl.Close()
}
