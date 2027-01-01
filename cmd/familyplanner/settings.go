package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gioui.org/app"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"familyplanner/internal/i18n"
	"familyplanner/internal/planner"
	"familyplanner/internal/rtsync"
	"familyplanner/internal/store"
)

// ---------------------------------------------------------------- "not saved" line

// storageNotice is a single thin line under the top bar while no folder is chosen:
// the calendar is visible and usable right away, and a folder can be chosen from here.
func (a *appUI) storageNotice(gtx layout.Context) layout.Dimensions {
	if a.pl.Store() != nil || playFlavor {
		return layout.Dimensions{}
	}
	if a.btnNoticePick.Clicked(gtx) {
		if pickerAvailable() {
			a.startPick()
		} else {
			a.panel, a.focusFolder = panelSettings, true
		}
	}
	a.pickMu.Lock()
	picking := a.picking
	a.pickMu.Unlock()
	label := T("Choose folder…")
	if picking {
		label = T("Choosing…")
	}
	m := record(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 4, Bottom: 4, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(a.th, T("Not saved: changes are kept only until the app is closed."))
					l.Color = colAmberTxt
					l.MaxLines = 2
					return l.Layout(gtx)
				}),
				space(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.button(gtx, &a.btnNoticePick, label, true, !picking)
				}),
			)
		})
	})
	w := gtx.Constraints.Max.X
	fillRect(gtx.Ops, image.Rect(0, 0, w, m.dims.Size.Y), colAmberBg)
	fillRect(gtx.Ops, image.Rect(0, m.dims.Size.Y-gtx.Dp(1), w, m.dims.Size.Y), colAmber)
	m.call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(w, m.dims.Size.Y)}
}

// ---------------------------------------------------------------- Settings panel

func (a *appUI) settingsPanel(gtx layout.Context) layout.Dimensions {
	for {
		ev, ok := a.folderEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			a.applyFolder(a.folderEd.Text())
		}
	}
	if a.focusFolder {
		gtx.Execute(key.FocusCmd{Tag: &a.folderEd})
		a.focusFolder = false
	}
	if a.btnApply.Clicked(gtx) {
		a.applyFolder(a.folderEd.Text())
	}
	if a.btnPick.Clicked(gtx) {
		a.startPick()
	}
	if a.btnClose.Clicked(gtx) {
		a.panel = panelNone
	}
	s := a.pl.Settings
	if !gtx.Focused(&a.startEd) && !gtx.Focused(&a.endEd) {
		if a.startEd.Text() == "" {
			a.startEd.SetText(strconv.Itoa(s.DayStart / 60))
		}
		if a.endEd.Text() == "" {
			a.endEd.SetText(strconv.Itoa(s.DayEnd / 60))
		}
	}
	for _, ed := range []*widget.Editor{&a.startEd, &a.endEd} {
		for {
			ev, ok := ed.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				a.applyRange()
			}
		}
	}
	if a.btnRange.Clicked(gtx) {
		a.applyRange()
	}
	if a.btnClock.Clicked(gtx) {
		s := a.pl.Settings
		s.Clock24 = !s.Clock24
		a.pl.SetSettings(s)
	}
	a.handleLanguage(gtx)
	a.handleSyncButtons(gtx)

	var rows []layout.Widget
	if !playFlavor {
		rows = append(rows, a.folderRows()...)
	}
	rows = append(rows, a.syncRows(gtx)...)
	rows = append(rows,
		a.heading(T("Day grid"), T("Start and end hours. Events outside the range are not lost: the grid expands.")),
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Max.X = gtx.Dp(90)
					return a.editorBox(gtx, &a.startEd, "7")
				}),
				space(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return material.Body1(a.th, "—").Layout(gtx) }),
				space(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Max.X = gtx.Dp(90)
					return a.editorBox(gtx, &a.endEd, "21")
				}),
				space(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.button(gtx, &a.btnRange, T("Apply"), false, true)
				}),
			)
		},
		a.heading(T("Time format"), T("12 hours with AM/PM is easier for children: “3 PM” instead of “15:00”. Applies to the screen and printing on all devices.")),
		func(gtx layout.Context) layout.Dimensions {
			label := T("Now: 12 hours (AM/PM) — switch to 24 hours")
			if a.pl.Settings.Clock24 {
				label = T("Now: 24 hours — switch to 12 hours (AM/PM)")
			}
			return a.button(gtx, &a.btnClock, label, false, true)
		},
		a.heading(T("Language"), languageNote()),
		a.languageRow,
		a.heading(T("About"), ""),
		a.note(F("Version %s · cold start: %s", version, a.startInfo())),
		func(gtx layout.Context) layout.Dimensions {
			if d := keyboardDiag(); d != "" {
				return a.note(d)(gtx)
			}
			return layout.Dimensions{}
		},
		a.note(T("Tips: drag a frame with the mouse to create an event; on a phone — long press. Double-click or F2 — rename. Delete — delete. Ctrl+Z / Ctrl+Shift+Z — undo and redo. PageUp / PageDown — previous/next day. Ctrl+P — print.")),
		func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnClose, T("Done"), false, true)
		},
	)
	return a.panelList(gtx, rows)
}

func (a *appUI) startInfo() string {
	if a.firstFrame <= 0 {
		return "…"
	}
	src := T("from process start")
	if !a.startFromOS {
		src = T("from Go initialization")
	}
	return F("%d ms to the first frame (%s)", a.firstFrame.Milliseconds(), src)
}

func (a *appUI) folderRows() []layout.Widget {
	a.pickMu.Lock()
	picking := a.picking
	a.pickMu.Unlock()
	folder := T("not chosen — data is kept only until the app is closed")
	if st := a.pl.Store(); st != nil {
		folder = st.Root
		if a.cfg.DataDir == "" {
			folder += " " + T("(inside the app)")
		}
	}
	rows := []layout.Widget{
		a.heading(T("Data folder"), T("The folder that Syncthing syncs. Each day is a separate JSON file.")),
		func(gtx layout.Context) layout.Dimensions { return a.editorBox(gtx, &a.folderEd, folderHint()) },
		func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.button(gtx, &a.btnApply, T("Apply"), true, true)
				}),
			}
			if pickerAvailable() {
				label := T("Choose…")
				if picking {
					label = T("Choosing…")
				}
				children = append(children, space(6),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.button(gtx, &a.btnPick, label, false, !picking) }))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		},
		a.note(T("Now:") + " " + folder),
	}
	if a.folderStatus != "" {
		rows = append(rows, a.noteColor(a.folderStatus, colBad))
	}
	return rows
}

func (a *appUI) applyRange() {
	h0, e0 := strconv.Atoi(strings.TrimSpace(a.startEd.Text()))
	h1, e1 := strconv.Atoi(strings.TrimSpace(a.endEd.Text()))
	if e0 != nil || e1 != nil || h0 < 0 || h1 > 24 || h1 <= h0 {
		a.flash(T("Enter hours from 0 to 24, the end later than the start"))
		return
	}
	s := a.pl.Settings
	s.DayStart, s.DayEnd = h0*60, h1*60
	a.pl.SetSettings(s)
	a.startEd.SetText("")
	a.endEd.SetText("")
}

// applyFolder switches the data folder. Unsaved data from temporary mode
// is moved into the new folder (only what is not there yet).
func (a *appUI) applyFolder(path string) {
	st, err := store.Open(path)
	if err != nil {
		a.folderStatus = err.Error()
		return
	}
	mem := a.pl.MemoryDocs()
	a.cfg.DataDir = st.Root
	a.cfg.save()
	a.folderEd.SetText(st.Root)
	date := a.pl.Day.Date
	moved, kept := migrate(st, mem)
	a.openStore(st, date)
	msg := T("Data folder:") + " " + st.Root
	if moved > 0 {
		msg += " · " + F("unsaved changes moved: %d", moved)
	}
	if kept > 0 {
		msg += " · " + F("already in the folder, not overwritten: %d", kept)
	}
	a.flash(msg)
}

// migrate writes temporary-mode documents into the folder without overwriting existing ones.
func migrate(st *store.Store, docs map[string][]byte) (moved, kept int) {
	for rel, b := range docs {
		if _, ok, err := st.Read(rel); err == nil && ok {
			kept++
			continue
		}
		if st.Write(rel, b) == nil {
			moved++
		}
	}
	return moved, kept
}

// ---------------------------------------------------------------- language

func (a *appUI) handleLanguage(gtx layout.Context) {
	set := func(l i18n.Lang) {
		if a.cfg.Lang == string(l) {
			return
		}
		a.cfg.Lang = string(l)
		a.cfg.save()
		i18n.Set(l)
		a.w.Option(app.Title(T("Family Planner")))
	}
	if a.btnLangAuto.Clicked(gtx) {
		set(i18n.Auto)
	}
	if a.btnLangEN.Clicked(gtx) {
		set(i18n.EN)
	}
	if a.btnLangRU.Clicked(gtx) {
		set(i18n.RU)
	}
}

func (a *appUI) languageRow(gtx layout.Context) layout.Dimensions {
	sys := i18n.NameEN
	if i18n.Detect() == i18n.RU {
		sys = i18n.NameRU
	}
	cur := i18n.Lang(a.cfg.Lang)
	if cur != i18n.EN && cur != i18n.RU {
		cur = i18n.Auto // unknown value in config.json: i18n.Set treats it as Auto too
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnLangAuto, F("As in the system (%s)", sys), cur == i18n.Auto, true)
		}),
		space(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnLangEN, i18n.NameEN, cur == i18n.EN, true)
		}),
		space(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnLangRU, i18n.NameRU, cur == i18n.RU, true)
		}),
	)
}

// languageNote explains the English fallback when the system language (e.g. Spanish
// or Vietnamese) has no translation; empty when the system language is supported.
func languageNote() string {
	if i18n.SystemSupported() {
		return ""
	}
	return F("The system language (%s) has no translation yet, so “As in the system” uses English.", i18n.SystemTag())
}

// ---------------------------------------------------------------- server synchronization

// stateDirFor keeps sync state separately for every data folder: when the folder
// changes, its files are compared with the shared state anew, not with the old folder's base.
func stateDirFor(root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(appDir(), "rtsync", hex.EncodeToString(sum[:6]))
}

func (a *appUI) startSync(codeText string) error {
	c, err := rtsync.ParseCode(codeText)
	if err != nil {
		return err
	}
	if c.Key == nil {
		return errors.New(i18n.N("This is a server code: press “Create family” to make a family code"))
	}
	st := a.pl.Store()
	if st == nil {
		return errors.New("folder is not specified")
	}
	a.stopSync()
	e, err := rtsync.New(rtsync.Options{Code: c, StateDir: stateDirFor(st.Root), Root: st.Root,
		Valid: planner.Synced, OnChange: a.w.Invalidate})
	if err != nil {
		return err
	}
	a.eng = e
	a.pl.SetSync(e)
	a.familyCodeEd.SetText(c.String())
	return nil
}

func (a *appUI) stopSync() {
	if a.eng == nil {
		return
	}
	if a.pl != nil {
		a.pl.SetSync(nil)
	}
	a.eng.Close()
	a.eng = nil
	a.syncPending = nil
}

// processSync shows edits from other devices; during a gesture or title entry
// it postpones them, like external file changes.
func (a *appUI) processSync() {
	if a.eng == nil {
		return
	}
	a.syncPending = append(a.syncPending, a.eng.TakeDirty()...)
	if len(a.syncPending) == 0 || a.grid.ctl.Active() || a.naming != nil {
		return
	}
	rels := a.syncPending
	a.syncPending = nil
	if a.pl.Reconcile(rels) && a.pl.Day.EventIndex(a.selected) < 0 {
		a.selected = ""
	}
}

// enableSync turns on sync with a family code. If no folder is chosen, data
// moves into the app's internal folder (otherwise there is nowhere to keep it between runs).
func (a *appUI) enableSync(code string) error {
	if _, err := rtsync.ParseCode(code); err != nil {
		return err
	}
	a.cfg.SyncCode = code
	if a.pl.Store() == nil {
		dir := privateDataDir()
		if dir == "" {
			return errors.New("folder is not specified")
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		st, err := store.Open(dir)
		if err != nil {
			return err
		}
		mem := a.pl.MemoryDocs()
		migrate(st, mem)
		a.cfg.save()
		a.openStore(st, a.pl.Day.Date) // starts synchronization
		if a.eng == nil {
			a.cfg.SyncCode = ""
			a.cfg.save()
			return errors.New(i18n.N("The connection code is not recognized"))
		}
		return nil
	}
	if err := a.startSync(code); err != nil {
		a.cfg.SyncCode = ""
		return err
	}
	a.cfg.save()
	return nil
}

func (a *appUI) handleSyncButtons(gtx layout.Context) {
	for {
		ev, ok := a.syncEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			a.connectSync()
		}
	}
	if a.btnSyncConnect.Clicked(gtx) {
		a.connectSync()
	}
	if a.btnSyncCreate.Clicked(gtx) {
		c, err := rtsync.ParseCode(a.syncEd.Text())
		if err != nil {
			a.syncMsg = T(err.Error())
		} else if err := a.enableSync(c.WithNewFamily().String()); err != nil {
			a.syncMsg = T(err.Error())
		} else {
			a.syncMsg = T("Family created. Copy the family code below to the other devices.")
			a.syncEd.SetText("")
		}
	}
	if a.btnSyncOff.Clicked(gtx) {
		a.stopSync()
		a.cfg.SyncCode = ""
		a.cfg.save()
		a.syncMsg = T("Real-time sync is off. The data stays on this device.")
	}
	if a.btnCopyCode.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(a.cfg.SyncCode))})
		a.flash(T("Family code copied"))
	}
}

func (a *appUI) connectSync() {
	c, err := rtsync.ParseCode(a.syncEd.Text())
	switch {
	case err != nil:
		a.syncMsg = T(err.Error())
	case c.Key == nil:
		a.syncMsg = T("This is a server code: press “Create family” to make a family code")
	default:
		if err := a.enableSync(c.String()); err != nil {
			a.syncMsg = T(err.Error())
			return
		}
		a.syncMsg = T("Connected. Other devices of the family will see changes within seconds.")
		a.syncEd.SetText("")
	}
}

func (a *appUI) syncRows(gtx layout.Context) []layout.Widget {
	rows := []layout.Widget{
		a.heading(T("Real-time sync"), T("Through your own server, in addition to Syncthing. Data is encrypted on the device; the server stores only ciphertext.")),
	}
	if a.eng == nil {
		rows = append(rows,
			func(gtx layout.Context) layout.Dimensions {
				return a.editorBox(gtx, &a.syncEd, T("Paste the code from the server or from another device"))
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.button(gtx, &a.btnSyncConnect, T("Connect"), true, a.syncEd.Len() > 0)
					}),
					space(6),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.button(gtx, &a.btnSyncCreate, T("Create family"), false, a.syncEd.Len() > 0)
					}),
				)
			},
			a.note(T("Family code (from another device) — “Connect”. Server code (printed by fpsync-server) — “Create family” on the first device.")),
		)
	} else {
		st := a.eng.Status()
		line := T(st.State)
		if st.Err != "" {
			line += ": " + T(st.Err)
		}
		if st.Pending > 0 {
			line += " · " + F("not sent yet: %d", st.Pending)
		}
		if !st.Synced.IsZero() {
			line += " · " + F("last exchange %s", st.Synced.Format(timeLayout(a.pl.Settings.Clock24)))
		}
		col := colMuted
		if st.State == rtsync.StateError {
			col = colBad
		}
		rows = append(rows,
			a.noteColor(line, col),
			a.note(T("Family code — paste it on the other devices. Anyone with this code can read and change the plan.")),
			func(gtx layout.Context) layout.Dimensions { return a.editorBox(gtx, &a.familyCodeEd, "") },
			func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.button(gtx, &a.btnCopyCode, T("Copy code"), false, true)
					}),
					space(6),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.button(gtx, &a.btnSyncOff, T("Disconnect"), false, true)
					}),
				)
			},
		)
	}
	if a.syncMsg != "" {
		rows = append(rows, a.note(a.syncMsg))
	}
	return rows
}

func timeLayout(h24 bool) string {
	if h24 {
		return "15:04"
	}
	return "3:04 PM"
}
