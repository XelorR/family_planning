package main

import (
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"familyplanner/internal/i18n"
	"familyplanner/internal/model"
	"familyplanner/internal/planner"
	"familyplanner/internal/rtsync"
)

// T and F are short names for translating UI strings.
var (
	T = i18n.T
	F = i18n.F
)

type panelKind uint8

const (
	panelNone panelKind = iota
	panelPeople
	panelSettings
	panelPrint
)

// naming is the open title field: for a new event from a frame, or for renaming.
type naming struct {
	create bool
	id     string
	start  int
	end    int
	people []model.PersonID
}

type appUI struct {
	w    *app.Window
	th   *material.Theme
	grid *gridView
	cfg  config
	pl   *planner.Planner

	watch       *watcher
	extPending  []string
	started     time.Time
	startFromOS bool
	firstFrame  time.Duration

	selected  string
	naming    *naming
	nameEd    widget.Editor
	focusName bool
	panel     panelKind
	dayOpened bool

	flashMsg   string
	flashUntil time.Time
	asyncMu    sync.Mutex
	asyncMsg   string // message from a background goroutine (shown in the next frame)

	// top bar
	btnPrev, btnToday, btnNext, btnUndo, btnRedo, btnView, btnPeople, btnSettings, btnPrintTop widget.Clickable
	presence                                                                                   map[model.PersonID]*widget.Bool
	chips                                                                                      widget.List

	// bottom bar
	btnRename, btnDelete, btnNameOK, btnNameCancel widget.Clickable

	// members
	personEd    map[model.PersonID]*widget.Editor
	personArch  map[model.PersonID]*widget.Clickable
	addEd       widget.Editor
	btnAdd      widget.Clickable
	panelScroll widget.List
	btnClose    widget.Clickable

	// settings
	folderEd          widget.Editor
	btnApply, btnPick widget.Clickable
	startEd, endEd    widget.Editor
	btnRange          widget.Clickable
	btnClock          widget.Clickable
	folderStatus      string
	pickMu            sync.Mutex
	picking           bool
	picked            *string
	pickErr           string
	focusFolder       bool
	// the "changes are not saved" line
	btnNoticePick widget.Clickable
	// language
	btnLangAuto, btnLangEN, btnLangRU widget.Clickable
	// server synchronization
	eng                                                    *rtsync.Engine
	syncEd, familyCodeEd                                   widget.Editor
	btnSyncConnect, btnSyncCreate, btnSyncOff, btnCopyCode widget.Clickable
	syncMsg                                                string
	syncPending                                            []string

	// printing
	prn printState
}

func (a *appUI) initWidgets() {
	a.nameEd = widget.Editor{SingleLine: true, Submit: true}
	a.addEd = widget.Editor{SingleLine: true, Submit: true}
	a.folderEd = widget.Editor{SingleLine: true, Submit: true}
	a.startEd = widget.Editor{SingleLine: true, Submit: true}
	a.endEd = widget.Editor{SingleLine: true, Submit: true}
	a.syncEd = widget.Editor{SingleLine: true, Submit: true}
	a.familyCodeEd = widget.Editor{SingleLine: true, ReadOnly: true}
	a.folderEd.SetText(a.cfg.DataDir)
	a.presence = map[model.PersonID]*widget.Bool{}
	a.personEd = map[model.PersonID]*widget.Editor{}
	a.personArch = map[model.PersonID]*widget.Clickable{}
	a.chips.Axis = layout.Horizontal
	a.panelScroll.Axis = layout.Vertical
}

func (a *appUI) flash(msg string) {
	a.flashMsg, a.flashUntil = msg, time.Now().Add(5*time.Second)
	time.AfterFunc(5*time.Second+50*time.Millisecond, a.w.Invalidate)
}

// flashErr shows a planner error: error texts are translation keys.
func (a *appUI) flashErr(err error) { a.flash(T(err.Error())) }

// asyncFlash shows a message from a background goroutine.
func (a *appUI) asyncFlash(msg string) {
	a.asyncMu.Lock()
	a.asyncMsg = msg
	a.asyncMu.Unlock()
	a.w.Invalidate()
}

// ---------------------------------------------------------------- frame

func (a *appUI) Layout(gtx layout.Context) layout.Dimensions {
	paint.Fill(gtx.Ops, colWhite)
	a.asyncMu.Lock()
	if a.asyncMsg != "" {
		a.flash(a.asyncMsg)
		a.asyncMsg = ""
	}
	a.asyncMu.Unlock()
	a.processExternal()
	a.processSync()
	a.processPick()
	a.handleKeys(gtx)
	a.handleTopButtons(gtx)
	if msg := a.pl.SaveError(); msg != "" {
		a.flash(msg)
	}

	narrow := gtx.Constraints.Max.X < gtx.Dp(760)
	if a.naming != nil {
		return a.namingLayout(gtx, narrow)
	}
	return a.mainLayout(gtx, narrow)
}

func (a *appUI) mainLayout(gtx layout.Context, narrow bool) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.topBar(gtx, narrow) }),
		layout.Rigid(a.storageNotice),
		layout.Rigid(a.peopleChips),
		layout.Rigid(a.banner),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			switch a.panel {
			case panelPeople:
				return a.peoplePanel(gtx)
			case panelSettings:
				return a.settingsPanel(gtx)
			case panelPrint:
				return a.printPanel(gtx)
			}
			return a.grid.Layout(gtx, a)
		}),
		layout.Rigid(a.bottomBar),
	)
}

// Heights (dp) for the title-entry layout: below shortWindowDp the rows above the grid
// are hidden, below minGridDp the grid is hidden too.
const (
	shortWindowDp = 480
	minGridDp     = 96
)

// namingLayout is the frame layout while an event title is being typed.
//
// On a phone the on-screen keyboard takes about half of the window (the window is resized,
// or on Android 15+ the keyboard arrives as a bottom inset). With the regular vertical Flex
// the rigid rows above the grid (the two-row top bar, member chips, notices) were laid out
// first and the title bar got only what was left: it jumped up and was squashed into a thin
// line. Here the title bar is measured first at its natural height and pinned to the bottom
// edge, right above the keyboard; the rows above the grid are dropped when the window is
// short, and the grid gets whatever space remains.
func (a *appUI) namingLayout(gtx layout.Context, narrow bool) layout.Dimensions {
	full := gtx.Constraints.Max
	bgtx := gtx
	bgtx.Constraints = layout.Constraints{Min: image.Pt(full.X, 0), Max: full}
	bar := record(bgtx, a.nameBar)
	if a.naming == nil {
		// Saved or cancelled while handling this frame's events: draw the regular frame.
		return a.mainLayout(gtx, narrow)
	}
	barH := bar.dims.Size.Y
	if barH > full.Y {
		barH = full.Y
	}
	rest := full.Y - barH
	var children []layout.FlexChild
	if rest >= gtx.Dp(shortWindowDp) {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.topBar(gtx, narrow) }),
			layout.Rigid(a.storageNotice),
			layout.Rigid(a.peopleChips),
			layout.Rigid(a.banner),
		)
	}
	children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		if gtx.Constraints.Max.Y < gtx.Dp(minGridDp) {
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}
		return a.grid.Layout(gtx, a)
	}))
	top := gtx
	top.Constraints = layout.Constraints{Min: image.Pt(full.X, rest), Max: image.Pt(full.X, rest)}
	layout.Flex{Axis: layout.Vertical}.Layout(top, children...)

	off := op.Offset(image.Pt(0, rest)).Push(gtx.Ops)
	bar.call.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: full}
}

func (a *appUI) processExternal() {
	a.extPending = append(a.extPending, a.watch.take()...)
	if len(a.extPending) == 0 || a.grid.ctl.Active() || a.naming != nil {
		return // do not reload the day in the middle of a gesture or title entry
	}
	paths := a.extPending
	a.extPending = nil
	if a.pl.External(paths) {
		if a.pl.Day.EventIndex(a.selected) < 0 {
			a.selected = ""
		}
		a.flash(T("Data updated from another device"))
	}
}

func (a *appUI) openDay(date string) {
	a.cancelNaming()
	a.grid.ctl.Reset()
	a.pl.Open(date)
	a.selected = ""
	a.dayOpened = true
}

// ---------------------------------------------------------------- keyboard

func (a *appUI) handleKeys(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: "Z", Required: key.ModShortcut, Optional: key.ModShift},
			key.Filter{Name: "Y", Required: key.ModShortcut},
			key.Filter{Name: "P", Required: key.ModShortcut},
			key.Filter{Name: key.NameDeleteForward},
			key.Filter{Name: key.NameDeleteBackward},
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: key.NameF2},
			key.Filter{Name: key.NamePageUp},
			key.Filter{Name: key.NamePageDown},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		typing := a.naming != nil || a.panel != panelNone
		switch e.Name {
		case key.NameEscape:
			switch {
			case a.naming != nil:
				a.cancelNaming()
			case a.grid.ctl.Active():
				a.grid.ctl.Reset()
			case a.panel != panelNone:
				a.panel = panelNone
			default:
				a.selected = ""
			}
		case "Z":
			if typing {
				continue
			}
			if e.Modifiers.Contain(key.ModShift) {
				a.redo()
			} else {
				a.undo()
			}
		case "Y":
			if !typing {
				a.redo()
			}
		case "P":
			if a.naming == nil {
				a.togglePanel(panelPrint)
			}
		case key.NameDeleteForward, key.NameDeleteBackward:
			if !typing && a.selected != "" {
				a.deleteSelected()
			}
		case key.NameF2:
			if !typing && a.selected != "" {
				a.startRename(a.selected)
			}
		case key.NamePageUp:
			if !typing {
				a.openDay(model.AddDays(a.pl.Day.Date, -1))
			}
		case key.NamePageDown:
			if !typing {
				a.openDay(model.AddDays(a.pl.Day.Date, 1))
			}
		}
	}
}

func (a *appUI) undo() {
	a.grid.ctl.Reset()
	if a.pl.Undo() && a.pl.Day.EventIndex(a.selected) < 0 {
		a.selected = ""
	}
}

func (a *appUI) redo() {
	a.grid.ctl.Reset()
	if a.pl.Redo() && a.pl.Day.EventIndex(a.selected) < 0 {
		a.selected = ""
	}
}

func (a *appUI) deleteSelected() {
	if err := a.pl.DeleteEvent(a.selected); err != nil {
		a.flashErr(err)
		return
	}
	a.selected = ""
}

// ---------------------------------------------------------------- event title

func (a *appUI) startNaming(n *naming) {
	a.naming = n
	a.nameEd.SetText("")
	a.focusName = true
	a.panel = panelNone
}

func (a *appUI) startRename(id string) {
	i := a.pl.Day.EventIndex(id)
	if i < 0 {
		return
	}
	if a.pl.ReadOnly != "" {
		a.flash(a.pl.ReadOnly)
		return
	}
	a.selected = id
	a.naming = &naming{id: id}
	a.nameEd.SetText(a.pl.Day.Events[i].Title)
	a.nameEd.SetCaret(a.nameEd.Len(), 0) // select all
	a.focusName = true
}

func (a *appUI) cancelNaming() {
	a.naming = nil
}

func (a *appUI) commitNaming(title string) {
	n := a.naming
	a.naming = nil
	title = strings.TrimSpace(title)
	if n == nil || title == "" {
		return // an empty title acts as cancel
	}
	if n.create {
		id, err := a.pl.CreateEvent(title, n.start, n.end, n.people)
		if err != nil {
			a.flashErr(err)
			return
		}
		a.selected = id
		return
	}
	i := a.pl.Day.EventIndex(n.id)
	if i < 0 {
		return
	}
	e := a.pl.Day.Events[i].Clone()
	e.Title = title
	if err := a.pl.UpdateEvent(e); err != nil {
		a.flashErr(err)
	}
}

// ---------------------------------------------------------------- top bar

func (a *appUI) handleTopButtons(gtx layout.Context) {
	if a.btnPrev.Clicked(gtx) {
		a.openDay(model.AddDays(a.pl.Day.Date, -1))
	}
	if a.btnNext.Clicked(gtx) {
		a.openDay(model.AddDays(a.pl.Day.Date, 1))
	}
	if a.btnToday.Clicked(gtx) {
		a.openDay(today())
	}
	if a.btnUndo.Clicked(gtx) {
		a.undo()
	}
	if a.btnRedo.Clicked(gtx) {
		a.redo()
	}
	if a.btnView.Clicked(gtx) {
		a.cfg.Transposed = !a.cfg.Transposed
		a.cfg.save()
		a.grid.scroll.X, a.grid.scroll.Y = a.grid.scroll.Y, a.grid.scroll.X
	}
	if a.btnPeople.Clicked(gtx) {
		a.togglePanel(panelPeople)
	}
	if a.btnSettings.Clicked(gtx) {
		a.togglePanel(panelSettings)
	}
	if a.btnPrintTop.Clicked(gtx) {
		a.togglePanel(panelPrint)
	}
}

func (a *appUI) togglePanel(p panelKind) {
	a.cancelNaming()
	if p == panelPrint {
		a.prn.mu.Lock()
		a.prn.status = "" // a stale "PDF saved" is not needed when reopening
		a.prn.mu.Unlock()
	}
	if a.panel == p {
		a.panel = panelNone
	} else {
		a.panel = p
	}
}

func (a *appUI) button(gtx layout.Context, c *widget.Clickable, label string, primary, enabled bool) layout.Dimensions {
	b := material.Button(a.th, c, label)
	b.TextSize = 13
	b.Inset = layout.Inset{Top: 7, Bottom: 7, Left: 10, Right: 10}
	b.CornerRadius = 6
	if !primary {
		b.Background, b.Color = colBrand20, colBrand80
	}
	if !enabled {
		gtx = gtx.Disabled()
	}
	return b.Layout(gtx)
}

func space(w unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Width: w}.Layout) }

func (a *appUI) topBar(gtx layout.Context, narrow bool) layout.Dimensions {
	nav := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.button(gtx, &a.btnPrev, "‹", false, true) }),
			space(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.button(gtx, &a.btnToday, T("Today"), false, a.pl.Day.Date != today())
			}),
			space(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.button(gtx, &a.btnNext, "›", false, true) }),
			space(12),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(a.th, 17, model.HumanDate(a.pl.Day.Date))
				l.Color = colNavy
				l.Font.Weight = font.Bold
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
		)
	}
	view := "↔ " + T("Rotate")
	history := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnUndo, T("Undo"), false, a.pl.CanUndo())
		}),
		space(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnRedo, T("Redo"), false, a.pl.CanRedo())
		}),
		space(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.button(gtx, &a.btnView, view, false, true) }),
	}
	panels := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnPeople, T("Members"), a.panel == panelPeople, true)
		}),
		space(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnPrintTop, T("Print"), a.panel == panelPrint, true)
		}),
		space(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnSettings, T("Settings"), a.panel == panelSettings, true)
		}),
	}
	row := func(children []layout.FlexChild) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		}
	}
	tools := row(append(append(append([]layout.FlexChild{}, history...), space(4)), panels...))
	return layout.Inset{Top: 8, Bottom: 4, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if narrow {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(nav),
				layout.Rigid(layout.Spacer{Height: 6}.Layout),
				// one row does not fit on a phone: "Settings" used to run off the edge
				layout.Rigid(row(history)),
				layout.Rigid(layout.Spacer{Height: 4}.Layout),
				layout.Rigid(row(panels)),
			)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, nav), space(12), layout.Rigid(tools))
	})
}

// peopleChips are the "who takes part today" checkboxes.
func (a *appUI) peopleChips(gtx layout.Context) layout.Dimensions {
	var ids []model.PersonID
	for _, p := range a.pl.Family.People {
		if !p.Archived || a.pl.Day.Present(p.ID) {
			ids = append(ids, p.ID)
		}
	}
	for _, id := range ids {
		b := a.presence[id]
		if b == nil {
			b = new(widget.Bool)
			a.presence[id] = b
		}
		if b.Update(gtx) {
			if err := a.pl.SetPresent(id, b.Value); err != nil {
				a.flashErr(err)
			}
		}
		b.Value = a.pl.Day.Present(id)
	}
	return layout.Inset{Left: 8, Right: 8, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(a.th, &a.chips).Layout(gtx, len(ids), func(gtx layout.Context, i int) layout.Dimensions {
			cb := material.CheckBox(a.th, a.presence[ids[i]], a.pl.Family.Name(ids[i]))
			cb.Color, cb.IconColor = colText, colBrand80
			return layout.Inset{Right: 8}.Layout(gtx, cb.Layout)
		})
	})
}

// banner shows warnings: read-only, errors, missing folder.
func (a *appUI) banner(gtx layout.Context) layout.Dimensions {
	var msg string
	switch {
	case a.pl.ReadOnly != "":
		msg = a.pl.ReadOnly
	case time.Now().Before(a.flashUntil):
		msg = a.flashMsg
	case a.pl.Notice != "":
		msg = a.pl.Notice
	}
	if msg == "" {
		return layout.Dimensions{}
	}
	return layout.Inset{Left: 12, Right: 12, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		m := record(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(a.th, msg)
				l.Color = colAmberTxt
				return l.Layout(gtx)
			})
		})
		box(gtx.Ops, image.Rectangle{Max: m.dims.Size}, gtx.Dp(6), colAmberBg, colAmber, 1)
		m.call.Add(gtx.Ops)
		return m.dims
	})
}

// ---------------------------------------------------------------- bottom bar

func (a *appUI) bottomBar(gtx layout.Context) layout.Dimensions {
	switch {
	case a.naming != nil:
		return a.nameBar(gtx)
	case a.selected != "" && a.panel == panelNone:
		return a.selectionBar(gtx)
	}
	return layout.Dimensions{}
}

func (a *appUI) nameBar(gtx layout.Context) layout.Dimensions {
	if a.focusName {
		gtx.Execute(key.FocusCmd{Tag: &a.nameEd})
		gtx.Execute(key.SoftKeyboardCmd{Show: true})
		a.focusName = false
	}
	for {
		ev, ok := a.nameEd.Update(gtx)
		if !ok {
			break
		}
		if s, ok := ev.(widget.SubmitEvent); ok {
			a.commitNaming(s.Text)
			return layout.Dimensions{}
		}
	}
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &a.nameEd, Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			a.cancelNaming()
			return layout.Dimensions{}
		}
	}
	if a.btnNameOK.Clicked(gtx) {
		a.commitNaming(a.nameEd.Text())
		return layout.Dimensions{}
	}
	if a.btnNameCancel.Clicked(gtx) {
		a.cancelNaming()
		return layout.Dimensions{}
	}
	n := a.naming
	label := T("Rename")
	if n.create {
		label = fmt.Sprintf("%s · %s", model.FormatRange(n.start, n.end, a.pl.Settings.Clock24), joinNames(a, n.people))
	}
	return a.barFrame(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(a.th, label+"   ·   "+T("Enter — save, Esc — cancel"))
				l.Color = colMuted
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return a.editorBox(gtx, &a.nameEd, T("Title")) }),
					space(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.button(gtx, &a.btnNameOK, T("Save"), true, true)
					}),
					space(4),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.button(gtx, &a.btnNameCancel, T("Cancel"), false, true)
					}),
				)
			}),
		)
	})
}

func (a *appUI) selectionBar(gtx layout.Context) layout.Dimensions {
	i := a.pl.Day.EventIndex(a.selected)
	if i < 0 {
		a.selected = ""
		return layout.Dimensions{}
	}
	if a.btnRename.Clicked(gtx) {
		a.startRename(a.selected)
	}
	if a.btnDelete.Clicked(gtx) {
		a.deleteSelected()
		return layout.Dimensions{}
	}
	e := a.pl.Day.Events[i]
	info := fmt.Sprintf("%s   %s · %s", e.Title, model.FormatRange(e.Start, e.End, a.pl.Settings.Clock24), joinNames(a, e.People))
	if model.Conflicts(a.pl.Day)[e.ID] {
		info += "   · " + T("overlaps with another activity")
	}
	return a.barFrame(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				l := material.Body1(a.th, info)
				l.MaxLines = 2
				return l.Layout(gtx)
			}),
			space(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.button(gtx, &a.btnRename, T("Rename"), false, a.pl.ReadOnly == "")
			}),
			space(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.button(gtx, &a.btnDelete, T("Delete"), false, a.pl.ReadOnly == "")
			}),
		)
	})
}

func (a *appUI) barFrame(gtx layout.Context, w layout.Widget) layout.Dimensions {
	m := record(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 10, Bottom: 10, Left: 12, Right: 12}.Layout(gtx, w)
	})
	fillRect(gtx.Ops, image.Rectangle{Max: m.dims.Size}, colBrand10)
	fillRect(gtx.Ops, image.Rect(0, 0, m.dims.Size.X, gtx.Dp(1)), colLine)
	m.call.Add(gtx.Ops)
	return m.dims
}

func (a *appUI) editorBox(gtx layout.Context, ed *widget.Editor, hint string) layout.Dimensions {
	return widget.Border{Color: colBrand40, CornerRadius: 6, Width: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 8, Bottom: 8, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			e := material.Editor(a.th, ed, hint)
			e.TextSize = 15
			// Reserve at least one line so the field never collapses into a border-only strip.
			if min := gtx.Sp(e.TextSize * 1.4); gtx.Constraints.Min.Y < min && gtx.Constraints.Max.Y >= min {
				gtx.Constraints.Min.Y = min
			}
			return e.Layout(gtx)
		})
	})
}

// ---------------------------------------------------------------- Members panel

func (a *appUI) peoplePanel(gtx layout.Context) layout.Dimensions {
	for {
		ev, ok := a.addEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			a.addPerson()
		}
	}
	if a.btnAdd.Clicked(gtx) {
		a.addPerson()
	}
	if a.btnClose.Clicked(gtx) {
		a.panel = panelNone
	}
	people := a.pl.Family.People
	rows := []layout.Widget{
		a.heading(T("Members"), T("Press Enter to rename. Archiving hides a member from new days; their events are kept.")),
	}
	for _, p := range people {
		p := p
		ed := a.personEd[p.ID]
		if ed == nil {
			ed = &widget.Editor{SingleLine: true, Submit: true}
			a.personEd[p.ID] = ed
			a.personArch[p.ID] = new(widget.Clickable)
		}
		for {
			ev, ok := ed.Update(gtx)
			if !ok {
				break
			}
			if s, ok := ev.(widget.SubmitEvent); ok {
				if err := a.pl.RenamePerson(p.ID, s.Text); err != nil {
					a.flashErr(err)
				}
			}
		}
		if !gtx.Focused(ed) && ed.Text() != p.Name {
			ed.SetText(p.Name)
		}
		arch := a.personArch[p.ID]
		if arch.Clicked(gtx) {
			if err := a.pl.ArchivePerson(p.ID, !p.Archived); err != nil {
				a.flashErr(err)
			}
		}
		label := T("Archive")
		if p.Archived {
			label = T("Restore")
		}
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return a.editorBox(gtx, ed, T("Name")) }),
				space(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.button(gtx, arch, label, false, true) }),
			)
		})
	}
	rows = append(rows,
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return a.editorBox(gtx, &a.addEd, T("New member"))
				}),
				space(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.button(gtx, &a.btnAdd, T("Add"), true, true)
				}),
			)
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.button(gtx, &a.btnClose, T("Done"), false, true)
		},
	)
	return a.panelList(gtx, rows)
}

func (a *appUI) addPerson() {
	if _, err := a.pl.AddPerson(a.addEd.Text()); err != nil {
		a.flashErr(err)
		return
	}
	a.addEd.SetText("")
}

func (a *appUI) startPick() {
	a.pickMu.Lock()
	if a.picking {
		a.pickMu.Unlock()
		return
	}
	a.picking = true
	a.pickMu.Unlock()
	go func() {
		path, err := pickFolder()
		a.pickMu.Lock()
		a.picking = false
		if err != nil {
			a.pickErr = err.Error()
		} else if path != "" {
			a.picked = &path
		}
		a.pickMu.Unlock()
		a.w.Invalidate()
	}()
}

func (a *appUI) processPick() {
	a.pickMu.Lock()
	picked, perr := a.picked, a.pickErr
	a.picked, a.pickErr = nil, ""
	a.pickMu.Unlock()
	if perr != "" {
		a.folderStatus = perr
		a.flash(perr)
	}
	if picked != nil {
		a.folderEd.SetText(*picked)
		a.applyFolder(*picked)
	}
}

// ---------------------------------------------------------------- shared panel elements

func (a *appUI) panelList(gtx layout.Context, rows []layout.Widget) layout.Dimensions {
	// The panel fills the window; text is a centered column no wider than 880 dp so that lines
	// do not stretch to an unreadable length on a wide monitor.
	full := gtx.Constraints.Max
	w := full.X - gtx.Dp(32)
	if max := gtx.Dp(880); w > max {
		w = max
	}
	if w < 0 {
		w = 0
	}
	defer op.Offset(image.Pt((full.X-w)/2, gtx.Dp(8))).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(w, maxInt(0, full.Y-gtx.Dp(16)))}
	material.List(a.th, &a.panelScroll).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Bottom: 10}.Layout(gtx, rows[i])
	})
	return layout.Dimensions{Size: full}
}

func (a *appUI) heading(title, sub string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.H6(a.th, title)
				l.Color = colNavy
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if sub == "" {
					return layout.Dimensions{}
				}
				l := material.Body2(a.th, sub)
				l.Color = colMuted
				return l.Layout(gtx)
			}),
		)
	}
}

func (a *appUI) note(s string) layout.Widget { return a.noteColor(s, colMuted) }

func (a *appUI) noteColor(s string, c colorT) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Body2(a.th, s)
		l.Color = c
		return l.Layout(gtx)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
