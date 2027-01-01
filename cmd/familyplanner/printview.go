package main

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sync"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"familyplanner/internal/fonts"
	"familyplanner/internal/model"
	"familyplanner/internal/pdf"
	"familyplanner/internal/sheet"
	"familyplanner/internal/store"
)

// ---------------------------------------------------------------- printing: state

const printTypeface = "FP Print"

// printState is the Print panel: orientation, blank template, background save and print.
type printState struct {
	btnPortrait, btnLandscape, btnBlank, btnSave, btnPrint, btnClose widget.Clickable
	blank                                                            bool

	shaperOnce sync.Once
	shaper     *text.Shaper

	mu     sync.Mutex
	busy   bool
	result string // message when a background operation finishes
	isErr  bool
	status string
	bad    bool
}

// previewShaper is a separate shaper with the sheet font. It is created when the panel
// is first opened so it does not slow down cold start.
func (ps *printState) previewShaper() *text.Shaper {
	ps.shaperOnce.Do(func() {
		var faces []font.FontFace
		for _, src := range [][]byte{fonts.Regular, fonts.Bold} {
			ff, err := opentype.ParseCollection(src)
			if err != nil {
				continue
			}
			for i := range ff {
				ff[i].Font.Typeface = printTypeface
			}
			faces = append(faces, ff...)
		}
		ps.shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
	})
	return ps.shaper
}

func (a *appUI) printOptions() sheet.Options {
	o := sheet.Options{Blank: a.prn.blank}
	if a.cfg.PrintLandscape {
		o.Orientation = sheet.Landscape
	}
	return o
}

func (a *appUI) buildSheet() sheet.Page {
	return sheet.Build(a.pl.Day, a.pl.Family, a.pl.Settings, a.pl.Columns(), a.printOptions())
}

func (a *appUI) pdfName() string {
	o := a.printOptions()
	kind := T("Plan")
	if o.Blank {
		kind = T("Template")
	}
	return fmt.Sprintf("%s %s (%s).pdf", kind, a.pl.Day.Date, o.Orientation)
}

// runPrintJob builds the PDF in the background: the UI does not wait for the file write.
func (a *appUI) runPrintJob(toPrinter bool) {
	ps := &a.prn
	ps.mu.Lock()
	if ps.busy {
		ps.mu.Unlock()
		return
	}
	ps.busy = true
	ps.mu.Unlock()

	page, name, title := a.buildSheet(), a.pdfName(), model.HeaderDate(a.pl.Day.Date)
	landscape := a.cfg.PrintLandscape
	go func() {
		msg, isErr := func() (string, bool) {
			b, err := pdf.Write(page, title)
			if err != nil {
				return T("Could not build the PDF:") + " " + err.Error(), true
			}
			if toPrinter {
				dir := printCacheDir()
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return T("Could not prepare the file for printing:") + " " + err.Error(), true
				}
				path := filepath.Join(dir, name)
				if err := store.WriteFileAtomic(path, b); err != nil {
					return T("Could not prepare the file for printing:") + " " + err.Error(), true
				}
				if err := printPDF(path, name, landscape); err != nil {
					return err.Error(), true
				}
				return printHint(), false
			}
			path, err := savePDF(name, b)
			if err != nil {
				return T("Could not save the PDF:") + " " + err.Error(), true
			}
			return T("PDF saved:") + " " + path, false
		}()
		ps.mu.Lock()
		ps.busy, ps.result, ps.isErr = false, msg, isErr
		ps.mu.Unlock()
		a.w.Invalidate()
	}()
}

func printCacheDir() string {
	dir, err := app.DataDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "family-planner", "print")
}

// savePDF puts the file into Downloads (or the platform fallback folder) atomically.
func savePDF(name string, b []byte) (string, error) {
	if p, ok, err := platformSave(name, b); ok {
		return p, err
	}
	var lastErr error
	for _, dir := range saveDirs() {
		if dir == "" {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			lastErr = err
			continue
		}
		path := filepath.Join(dir, name)
		if err := store.WriteFileAtomic(path, b); err != nil {
			lastErr = err
			continue
		}
		afterSave(path)
		return path, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%s", T("no available folder"))
	}
	return "", lastErr
}

// ---------------------------------------------------------------- panel

func (a *appUI) printPanel(gtx layout.Context) layout.Dimensions {
	ps := &a.prn
	if ps.btnPortrait.Clicked(gtx) && a.cfg.PrintLandscape {
		a.cfg.PrintLandscape = false
		a.cfg.save()
	}
	if ps.btnLandscape.Clicked(gtx) && !a.cfg.PrintLandscape {
		a.cfg.PrintLandscape = true
		a.cfg.save()
	}
	if ps.btnBlank.Clicked(gtx) {
		ps.blank = !ps.blank
	}
	if ps.btnSave.Clicked(gtx) {
		a.runPrintJob(false)
	}
	if ps.btnPrint.Clicked(gtx) {
		a.runPrintJob(true)
	}
	if ps.btnClose.Clicked(gtx) {
		a.panel = panelNone
	}
	ps.mu.Lock()
	busy := ps.busy
	if ps.result != "" {
		ps.status, ps.bad, ps.result = ps.result, ps.isErr, ""
	}
	status, bad := ps.status, ps.bad
	ps.mu.Unlock()

	page := a.buildSheet()
	if status == "" {
		switch {
		case len(a.pl.Columns()) == 0:
			status = T("Nobody is marked as a member — the sheet will have no grid.")
		case page.Lost > 0:
			status, bad = F("Too many small events: %d footnotes did not fit; the sheet says so.", page.Lost), true
		case page.Footnotes > 0:
			status = F("Labels that did not fit (%d) are moved to footnotes at the bottom of the sheet.", page.Footnotes)
		default:
			status = T("One A4 sheet, black and white. It will print exactly like this.")
		}
	}
	land := a.cfg.PrintLandscape
	controls := func(gtx layout.Context) layout.Dimensions {
		blankLabel := T("Blank template")
		if ps.blank {
			blankLabel = "✓ " + blankLabel
		}
		saveLabel, printLabel := T("Save PDF"), T("Print…")
		if busy {
			saveLabel, printLabel = T("Preparing PDF…"), T("Preparing PDF…")
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.button(gtx, &ps.btnPortrait, T("Portrait"), !land, true)
			}),
			space(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.button(gtx, &ps.btnLandscape, T("Landscape"), land, true)
			}),
			space(12),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.button(gtx, &ps.btnBlank, blankLabel, ps.blank, true)
			}),
			layout.Flexed(1, layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.button(gtx, &ps.btnSave, saveLabel, false, !busy)
			}),
			space(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.button(gtx, &ps.btnPrint, printLabel, true, !busy)
			}),
			space(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.button(gtx, &ps.btnClose, T("Close"), false, true)
			}),
		)
	}
	statusColor := colMuted
	if bad {
		statusColor = colBad
	}
	return layout.Inset{Top: 4, Left: 12, Right: 12, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(controls),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(a.noteColor(status, statusColor)),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return a.drawPreview(gtx, page)
			}),
		)
	})
}

// ---------------------------------------------------------------- preview

// drawPreview draws the sheet with the same primitives that go into the PDF, fitted to the area.
func (a *appUI) drawPreview(gtx layout.Context, p sheet.Page) layout.Dimensions {
	size := gtx.Constraints.Max
	fillRect(gtx.Ops, image.Rectangle{Max: size}, colLineSoft)
	if size.X < 40 || size.Y < 40 {
		return layout.Dimensions{Size: size}
	}
	margin := float64(gtx.Dp(8))
	k := math.Min((float64(size.X)-2*margin)/p.W, (float64(size.Y)-2*margin)/p.H) // pixels per point
	ox := (float64(size.X) - p.W*k) / 2
	oy := (float64(size.Y) - p.H*k) / 2
	pg := image.Rect(int(ox), int(oy), int(ox+p.W*k), int(oy+p.H*k))
	fillRect(gtx.Ops, pg.Add(image.Pt(gtx.Dp(2), gtx.Dp(2))), colLine) // shadow
	fillRect(gtx.Ops, pg, colWhite)
	defer clip.Rect(pg).Push(gtx.Ops).Pop()

	pt := func(x, y float64) f32.Point { return f32.Pt(float32(ox+x*k), float32(oy+y*k)) }
	lw := func(w float64) float32 { return float32(math.Max(w*k, 1)) }
	black := rgb(0x000000)
	stroke := func(pts []f32.Point, closed bool, w float32) {
		if len(pts) < 2 {
			return
		}
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(pts[0])
		for _, q := range pts[1:] {
			path.LineTo(q)
		}
		if closed {
			path.Close()
		}
		paint.FillShape(gtx.Ops, black, clip.Stroke{Path: path.End(), Width: w}.Op())
	}
	shaper := a.prn.previewShaper()
	var textMat op.CallOp
	{
		m := op.Record(gtx.Ops)
		paint.ColorOp{Color: black}.Add(gtx.Ops)
		textMat = m.Stop()
	}
	pxPerSp := gtx.Metric.PxPerSp
	if pxPerSp <= 0 {
		pxPerSp = 1
	}
	for _, it := range p.Items {
		switch it.Kind {
		case sheet.KLine:
			for _, s := range dashes(it.X0, it.Y0, it.X1, it.Y1, it.Dash) {
				stroke([]f32.Point{pt(s[0], s[1]), pt(s[2], s[3])}, false, lw(it.Width))
			}
		case sheet.KRect:
			if it.Fill {
				fillRect(gtx.Ops, image.Rect(int(ox+it.X0*k), int(oy+it.Y0*k), int(math.Ceil(ox+it.X1*k)), int(math.Ceil(oy+it.Y1*k))), colWhite)
			}
			if it.Width > 0 {
				c := [][2]float64{{it.X0, it.Y0}, {it.X1, it.Y0}, {it.X1, it.Y1}, {it.X0, it.Y1}, {it.X0, it.Y0}}
				for i := 0; i < 4; i++ {
					for _, s := range dashes(c[i][0], c[i][1], c[i+1][0], c[i+1][1], it.Dash) {
						stroke([]f32.Point{pt(s[0], s[1]), pt(s[2], s[3])}, false, lw(it.Width))
					}
				}
			}
		case sheet.KPoly:
			pts := make([]f32.Point, len(it.Pts))
			for i, q := range it.Pts {
				pts[i] = pt(q.X, q.Y)
			}
			stroke(pts, it.Closed, lw(it.Width))
		case sheet.KText:
			px := it.Size * k
			if px < 2 {
				continue // too small to read; the text will be in the PDF
			}
			f := font.Font{Typeface: printTypeface}
			if it.Bold {
				f.Weight = font.Bold
			}
			asc := sheet.Ascent(it.Bold) * px
			origin := pt(it.X0, it.Y0)
			var tr op.TransformStack
			if it.Rot {
				tr = op.Affine(f32.Affine2D{}.Rotate(origin, -math.Pi/2)).Push(gtx.Ops)
			}
			off := op.Offset(image.Pt(int(math.Round(float64(origin.X))), int(math.Round(float64(origin.Y)-asc)))).Push(gtx.Ops)
			g := gtx
			g.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
			widget.Label{MaxLines: 1}.Layout(g, shaper, f, unit.Sp(float32(px)/pxPerSp), it.Text, textMat)
			off.Pop()
			if it.Rot {
				tr.Pop()
			}
		}
	}
	return layout.Dimensions{Size: size}
}

// dashes splits a segment into dashes by pattern (as in PDF); without a pattern it is the segment itself.
func dashes(x0, y0, x1, y1 float64, pattern []float64) [][4]float64 {
	if len(pattern) == 0 {
		return [][4]float64{{x0, y0, x1, y1}}
	}
	l := math.Hypot(x1-x0, y1-y0)
	period := 0.0
	for _, v := range pattern {
		period += v
	}
	if l == 0 || period <= 0 {
		return nil
	}
	dx, dy := (x1-x0)/l, (y1-y0)/l
	var out [][4]float64
	pos, i := 0.0, 0
	for pos < l && len(out) < 4000 {
		seg := pattern[i%len(pattern)]
		if i%2 == 0 {
			e := math.Min(pos+seg, l)
			out = append(out, [4]float64{x0 + dx*pos, y0 + dy*pos, x0 + dx*e, y0 + dy*e})
		}
		pos += seg
		i++
	}
	return out
}
