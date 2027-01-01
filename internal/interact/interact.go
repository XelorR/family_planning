// Package interact implements day-grid gestures (frame, move, resize, finger scrolling,
// long press) as a state machine with no GUI dependencies.
// The UI feeds pointer events in and applies the returned actions.
package interact

import (
	"time"

	"familyplanner/internal/grid"
	"familyplanner/internal/model"
)

type Source uint8

const (
	Mouse Source = iota
	Touch
)

type Kind uint8

const (
	Press Kind = iota
	Drag
	Release
	Cancel
	LongPress // sent by the UI when the finger has not moved within LongPressDelay
)

const (
	LongPressDelay = 450 * time.Millisecond
	DoubleClick    = 400 * time.Millisecond
)

// Input is a pointer event. X, Y are grid coordinates (scroll included),
// SX, SY are screen coordinates (for finger scrolling).
type Input struct {
	Kind   Kind
	Source Source
	X, Y   float32
	SX, SY float32
	Time   time.Time
}

type ActionKind uint8

const (
	None       ActionKind = iota
	Create                // create an event from the frame: Start, End, People → ask for a title
	Update                // save the modified event Event
	Select                // select event EventID ("" clears the selection)
	Rename                // open title editing for EventID
	Scroll                // scroll by DX, DY
	StartTimer            // start the long-press timer
)

type Action struct {
	Kind    ActionKind
	Start   int
	End     int
	People  []model.PersonID
	Event   model.Event
	EventID string
	DX, DY  float32
}

type mode uint8

const (
	idle mode = iota
	framing
	pendingTouch // finger on empty space or an unselected event: waiting for swipe, tap or long press
	pendingEdit  // press on an event: waiting for movement to start a move/resize
	editing
	scrolling
)

// Controller holds the state of the current gesture.
type Controller struct {
	Slop      float32 // movement threshold to start a gesture, px
	Gap       float32
	LaneShift float32
	Edge      float32 // handle thickness for the mouse
	TouchEdge float32 // handle thickness for a finger (larger)

	Selected string // selected event

	mode       mode
	src        Source
	px, py     float32 // press point in grid coordinates
	sx, sy     float32 // last screen point
	psx, psy   float32 // screen point of the press
	a, b       grid.Cell
	part       grid.Part
	zone       grid.Zone
	orig       model.Event
	preview    *model.Event
	lastClick  time.Time
	lastClickE string
	hitEvent   string
}

func New() *Controller {
	return &Controller{Slop: 6, Gap: 2, LaneShift: 10, Edge: 6, TouchEdge: 14}
}

// Frame is the current frame (for drawing); ok=false when there is none.
func (c *Controller) Frame(step int) (start, end, c0, c1 int, ok bool) {
	if c.mode != framing {
		return 0, 0, 0, 0, false
	}
	s, e, x0, x1 := grid.FrameSpan(c.a, c.b, step)
	return s, e, x0, x1, true
}

// Preview is the event being moved/resized (drawn instead of the original).
func (c *Controller) Preview() *model.Event {
	if c.mode == editing {
		return c.preview
	}
	return nil
}

// Active reports whether a gesture is in progress (the UI grabs the pointer and does not scroll the list).
func (c *Controller) Active() bool { return c.mode == framing || c.mode == editing }

// Zone under the point, for the mouse cursor.
func (c *Controller) ZoneAt(l grid.Layout, d model.Day, parts []grid.Part, x, y float32) grid.Zone {
	_, z := l.Hit(d, parts, x, y, c.Gap, c.LaneShift, c.Edge)
	return z
}

func (c *Controller) Reset() {
	c.mode, c.preview = idle, nil
}

// Handle processes an event and returns actions for the UI.
func (c *Controller) Handle(in Input, l grid.Layout, d model.Day, parts []grid.Part) []Action {
	switch in.Kind {
	case Press:
		return c.press(in, l, d, parts)
	case Drag:
		return c.drag(in, l, d)
	case Release:
		return c.release(in, l)
	case LongPress:
		if c.mode == pendingTouch && c.hitEvent == "" {
			c.mode = framing
			c.a = l.CellAt(c.px, c.py)
			c.b = c.a
		} else if c.mode == pendingTouch && c.hitEvent != "" {
			// long press on an event: select it and start moving right away
			c.Selected = c.hitEvent
			c.mode = pendingEdit
			return []Action{{Kind: Select, EventID: c.hitEvent}}
		}
	case Cancel:
		c.Reset()
	}
	return nil
}

func (c *Controller) press(in Input, l grid.Layout, d model.Day, parts []grid.Part) []Action {
	c.src, c.px, c.py, c.sx, c.sy, c.psx, c.psy = in.Source, in.X, in.Y, in.SX, in.SY, in.SX, in.SY
	c.preview, c.hitEvent = nil, ""
	edge := c.Edge
	if in.Source == Touch {
		edge = c.TouchEdge
	}
	pi, z := l.Hit(d, parts, in.X, in.Y, c.Gap, c.LaneShift, edge)
	if pi >= 0 {
		c.part, c.zone = parts[pi], z
		c.orig = d.Events[parts[pi].Event].Clone()
		c.hitEvent = c.orig.ID
	}
	switch {
	case in.Source == Touch && (pi < 0 || c.hitEvent != c.Selected):
		c.mode = pendingTouch
		return []Action{{Kind: StartTimer}}
	case pi >= 0:
		c.mode = pendingEdit
		if in.Source == Mouse {
			// double click on an event: edit the title
			if c.hitEvent == c.lastClickE && in.Time.Sub(c.lastClick) < DoubleClick {
				c.lastClick = time.Time{}
				c.mode = idle
				c.Selected = c.hitEvent
				return []Action{{Kind: Rename, EventID: c.hitEvent}}
			}
		}
		if c.Selected != c.hitEvent {
			c.Selected = c.hitEvent
			return []Action{{Kind: Select, EventID: c.hitEvent}}
		}
		return nil
	default:
		c.mode = framing
		c.a = l.CellAt(in.X, in.Y)
		c.b = c.a
		if c.Selected != "" {
			c.Selected = ""
			return []Action{{Kind: Select}}
		}
	}
	return nil
}

func (c *Controller) moved(in Input) bool {
	dx, dy := in.SX-c.psx, in.SY-c.psy
	return dx*dx+dy*dy > c.Slop*c.Slop
}

func (c *Controller) drag(in Input, l grid.Layout, d model.Day) []Action {
	defer func() { c.sx, c.sy = in.SX, in.SY }()
	switch c.mode {
	case pendingTouch:
		if !c.moved(in) {
			return nil
		}
		c.mode = scrolling
		fallthrough
	case scrolling:
		return []Action{{Kind: Scroll, DX: c.sx - in.SX, DY: c.sy - in.SY}}
	case framing:
		c.b = l.CellAt(in.X, in.Y)
	case pendingEdit:
		if !c.moved(in) {
			return nil
		}
		c.mode = editing
		fallthrough
	case editing:
		e := c.apply(in, l)
		c.preview = &e
	}
	return nil
}

func (c *Controller) apply(in Input, l grid.Layout) model.Event {
	t, p := l.ToTP(in.X, in.Y)
	t0, p0 := l.ToTP(c.px, c.py)
	switch c.zone {
	case grid.ZoneStart, grid.ZoneEnd:
		return grid.ResizeTime(c.orig, c.zone, l.MinuteAt(t), l.Step)
	case grid.ZoneLo, grid.ZoneHi:
		return grid.ResizePeople(c.orig, l.Cols, c.part.C0, c.part.C1, c.zone, l.ColAt(p))
	default:
		dSlots := l.MinuteAt(t) - l.MinuteAt(t0)
		return grid.Move(c.orig, l.Cols, l.ColAt(p)-l.ColAt(p0), dSlots)
	}
}

func (c *Controller) release(in Input, l grid.Layout) []Action {
	defer c.Reset()
	switch c.mode {
	case framing:
		c.b = l.CellAt(in.X, in.Y)
		s, e, c0, c1 := grid.FrameSpan(c.a, c.b, l.Step)
		if len(l.Cols) == 0 {
			return nil
		}
		return []Action{{Kind: Create, Start: s, End: e, People: append([]model.PersonID(nil), l.Cols[c0:c1+1]...)}}
	case editing:
		c.lastClick = time.Time{}
		e := c.apply(in, l)
		return []Action{{Kind: Update, Event: e}}
	case pendingTouch:
		// tap: select an event or clear the selection
		if c.hitEvent != c.Selected {
			c.Selected = c.hitEvent
			return []Action{{Kind: Select, EventID: c.hitEvent}}
		}
	case pendingEdit:
		if c.src == Mouse {
			// click without movement: remember it for a double click
			c.lastClick, c.lastClickE = in.Time, c.hitEvent
		}
		if c.src == Touch && c.hitEvent != "" && c.hitEvent == c.Selected {
			// second tap on the selected event: edit the title
			return []Action{{Kind: Rename, EventID: c.hitEvent}}
		}
	}
	return nil
}
