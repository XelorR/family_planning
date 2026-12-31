// Семейный планировщик — сетка дня (этап 2): участники, рамка, перенос,
// растягивание, отмена и повтор. Gio, без сети.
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
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"familyplanner/internal/model"
	"familyplanner/internal/planner"
	"familyplanner/internal/procstart"
	"familyplanner/internal/store"
)

var version = "dev" // -ldflags "-X main.version=..."

func main() {
	go func() {
		w := new(app.Window)
		w.Option(app.Title("Семейный планировщик"), app.Size(unit.Dp(1200), unit.Dp(820)))
		if err := run(w); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run(w *app.Window) error {
	a := newAppUI(w)
	defer a.pl.Close()
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			a.Layout(gtx)
			e.Frame(gtx.Ops)
			if a.firstFrame == 0 {
				a.firstFrame = time.Since(a.started)
			}
		}
	}
}

// ---------------------------------------------------------------- локальные настройки

// config хранится на устройстве (не синхронизируется): где папка данных и вид сетки.
type config struct {
	DataDir    string `json:"dataDir"`
	Transposed bool   `json:"transposed"`
	// PrintLandscape — последняя выбранная ориентация листа.
	PrintLandscape bool `json:"printLandscape,omitempty"`
}

func configPath() string {
	dir, err := app.DataDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "family-planner", "config.json")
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
	if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
		_ = store.WriteFileAtomic(p, b)
	}
}

// ---------------------------------------------------------------- опрос папки

// watcher раз в 2 с сравнивает отпечаток папки и сообщает изменившиеся файлы.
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

// ---------------------------------------------------------------- состояние

func newTheme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	th.Palette.Fg, th.Palette.Bg = colText, colWhite
	th.Palette.ContrastBg, th.Palette.ContrastFg = colBrand80, colWhite
	th.TextSize = 14
	return th
}

func today() string { return time.Now().Format(model.DateLayout) }

func newAppUI(w *app.Window) *appUI {
	a := &appUI{w: w, th: newTheme(), grid: newGridView(), cfg: loadConfig()}
	a.started, a.startFromOS = procstart.Time()
	a.initWidgets()
	var st *store.Store
	if a.cfg.DataDir != "" {
		var err error
		if st, err = store.Open(a.cfg.DataDir); err != nil {
			a.folderStatus = err.Error()
		}
	}
	a.openStore(st, today())
	if st == nil {
		a.panel = panelSettings
	}
	return a
}

// openStore переключает папку данных (nil — работа в памяти).
func (a *appUI) openStore(st *store.Store, date string) {
	if a.pl != nil {
		a.pl.Close()
	}
	a.watch.close()
	a.watch = nil
	a.pl = planner.New(st, date)
	if st != nil {
		a.watch = startWatcher(st, a.w)
		a.folderStatus = ""
	}
	a.dayOpened = true
	a.selected = ""
}
