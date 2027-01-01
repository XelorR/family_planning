package main

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"familyplanner/internal/grid"
	"familyplanner/internal/icons"
)

type colorT = color.NRGBA

// Focus Design palette.
var (
	colText     = rgb(0x292929)
	colMuted    = rgb(0x6b6b6b)
	colNavy     = rgb(0x17365d)
	colLine     = rgb(0xe8e6ee)
	colLineSoft = rgb(0xf3f2f7)
	colBrand10  = rgb(0xf7f5fc)
	colBrand20  = rgb(0xeeeaf7)
	colBrand40  = rgb(0xc9c0ea)
	colBrand60  = rgb(0x9a8ccb)
	colBrand80  = rgb(0x5f4ba0)
	colWhite    = rgb(0xffffff)
	colAmberBg  = rgb(0xfbf1e1)
	colAmber    = rgb(0xd9a462)
	colAmberTxt = rgb(0x8a6428)
	colOK       = rgb(0x2e7d5b)
	colBad      = rgb(0xa33333)
)

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

func alpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

func irect(r grid.Rect) image.Rectangle {
	return image.Rect(int(r.X0), int(r.Y0), int(r.X1), int(r.Y1))
}

func fillRect(ops *op.Ops, r image.Rectangle, c color.NRGBA) {
	if r.Empty() {
		return
	}
	paint.FillShape(ops, c, clip.Rect(r).Op())
}

// box draws a rounded rectangle with a fill and a border.
func box(ops *op.Ops, r image.Rectangle, radius int, fill, stroke color.NRGBA, width float32) {
	if r.Empty() {
		return
	}
	rr := clip.UniformRRect(r, radius)
	paint.FillShape(ops, fill, rr.Op(ops))
	if width > 0 {
		paint.FillShape(ops, stroke, clip.Stroke{Path: rr.Path(ops), Width: width}.Op())
	}
}

// textIn draws text inside a rectangle, clipped to it.
func textIn(gtx layout.Context, th *material.Theme, r image.Rectangle, pad int, size unit.Sp, s string,
	c color.NRGBA, maxLines int, bold bool, align text.Alignment) {
	inner := r.Inset(pad)
	if inner.Dx() <= 0 || inner.Dy() <= 0 {
		return
	}
	defer clip.Rect(inner).Push(gtx.Ops).Pop()
	defer op.Offset(inner.Min).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Exact(inner.Size())
	g.Constraints.Min = image.Point{}
	l := material.Label(th, size, s)
	l.Color = c
	l.MaxLines = maxLines
	l.Alignment = align
	if bold {
		l.Font.Weight = font.Bold
	}
	l.Layout(g)
}

// recorded is a recorded widget: measure its size first, then draw the background and the widget.
type recorded struct {
	call op.CallOp
	dims layout.Dimensions
}

func record(gtx layout.Context, w layout.Widget) recorded {
	m := op.Record(gtx.Ops)
	d := w(gtx)
	return recorded{call: m.Stop(), dims: d}
}

// drawIcon draws an outline icon from the built-in set in a size×size square.
func drawIcon(ops *op.Ops, ic *icons.Icon, at image.Point, size int, c color.NRGBA, width float32) {
	for i, l := range ic.Lines {
		if len(l) < 2 {
			continue
		}
		var p clip.Path
		p.Begin(ops)
		for j, q := range l {
			pt := f32.Pt(float32(at.X)+float32(q.X)*float32(size), float32(at.Y)+float32(q.Y)*float32(size))
			if j == 0 {
				p.MoveTo(pt)
			} else {
				p.LineTo(pt)
			}
		}
		if ic.Closed[i] {
			p.Close()
		}
		paint.FillShape(ops, c, clip.Stroke{Path: p.End(), Width: width}.Op())
	}
}
