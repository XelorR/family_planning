// Package icons — небольшой встроенный набор значков событий.
//
// Значки — контурные ломаные в квадрате 0..1 (y вниз): одинаково рисуются
// на экране, в предпросмотре и в PDF, печатаются чёрными линиями без заливки
// и не зависят от эмодзи-шрифтов системы.
package icons

import "math"

type Pt struct{ X, Y float64 }

// Icon — набор ломаных; Closed[i] — замкнута ли i-я. Name — английское название
// (ключ перевода: в интерфейсе показывать i18n.T(Name)).
type Icon struct {
	Key, Name string
	Lines     [][]Pt
	Closed    []bool
}

type builder struct{ ic Icon }

func (b *builder) poly(closed bool, pts ...float64) *builder {
	var l []Pt
	for i := 0; i+1 < len(pts); i += 2 {
		l = append(l, Pt{pts[i], pts[i+1]})
	}
	b.ic.Lines = append(b.ic.Lines, l)
	b.ic.Closed = append(b.ic.Closed, closed)
	return b
}

// arc — дуга окружности от a0 до a1 градусов (0° — вправо, по часовой, так как y вниз).
func (b *builder) arc(cx, cy, r, a0, a1 float64) *builder {
	n := int(math.Ceil(math.Abs(a1-a0)/15)) + 1
	var l []Pt
	for i := 0; i <= n; i++ {
		a := (a0 + (a1-a0)*float64(i)/float64(n)) * math.Pi / 180
		l = append(l, Pt{cx + r*math.Cos(a), cy + r*math.Sin(a)})
	}
	closed := math.Abs(a1-a0) >= 360
	if closed {
		l = l[:len(l)-1]
	}
	b.ic.Lines = append(b.ic.Lines, l)
	b.ic.Closed = append(b.ic.Closed, closed)
	return b
}

func (b *builder) circle(cx, cy, r float64) *builder { return b.arc(cx, cy, r, 0, 360) }

func icon(key, name string, f func(b *builder)) Icon {
	b := &builder{ic: Icon{Key: key, Name: name}}
	f(b)
	return b.ic
}

// All — значки в порядке показа в интерфейсе.
var All = []Icon{
	icon("school", "School", func(b *builder) { // раскрытая книга
		b.poly(true, .5, .25, .5, .85, .08, .78, .08, .18)
		b.poly(true, .5, .25, .92, .18, .92, .78, .5, .85)
	}),
	icon("sport", "Sport", func(b *builder) { // мяч
		b.circle(.5, .5, .4)
		b.poly(false, .1, .5, .9, .5)
		b.arc(.18, .5, .42, -42, 42)
		b.arc(.82, .5, .42, 138, 222)
	}),
	icon("food", "Food", func(b *builder) { // тарелка, вилка, нож
		b.circle(.52, .55, .3)
		b.circle(.52, .55, .17)
		b.poly(false, .1, .12, .1, .9)
		b.poly(false, .04, .12, .04, .32, .16, .32, .16, .12)
		b.poly(false, .94, .9, .94, .12, .88, .2, .88, .5, .94, .5)
	}),
	icon("sleep", "Sleep", func(b *builder) { // месяц
		b.arc(.5, .5, .38, 60, 300)
		b.arc(.72, .5, .32, 113, 247)
	}),
	icon("car", "Travel", func(b *builder) { // машина
		b.poly(true, .06, .68, .06, .48, .2, .46, .32, .28, .68, .28, .8, .46, .94, .5, .94, .68)
		b.circle(.27, .7, .1)
		b.circle(.73, .7, .1)
	}),
	icon("music", "Music", func(b *builder) { // нота
		b.circle(.32, .76, .14)
		b.poly(false, .46, .76, .46, .1, .82, .22, .82, .38, .46, .26)
	}),
	icon("doctor", "Doctor", func(b *builder) { // крест
		b.poly(true, .38, .1, .62, .1, .62, .38, .9, .38, .9, .62, .62, .62, .62, .9, .38, .9, .38, .62, .1, .62, .1, .38, .38, .38)
	}),
	icon("shop", "Shopping", func(b *builder) { // сумка
		b.poly(true, .14, .36, .86, .36, .8, .9, .2, .9)
		b.arc(.5, .36, .2, 180, 360)
	}),
	icon("walk", "Walk", func(b *builder) { // ёлка
		b.poly(true, .5, .06, .78, .44, .64, .44, .88, .76, .12, .76, .36, .44, .22, .44)
		b.poly(false, .5, .76, .5, .94)
	}),
	icon("work", "Work", func(b *builder) { // портфель
		b.poly(true, .08, .3, .92, .3, .92, .86, .08, .86)
		b.poly(false, .36, .3, .36, .16, .64, .16, .64, .3)
		b.poly(false, .08, .54, .92, .54)
	}),
	icon("home", "Home", func(b *builder) { // домик
		b.poly(true, .5, .08, .92, .46, .8, .46, .8, .9, .2, .9, .2, .46, .08, .46)
		b.poly(false, .42, .9, .42, .64, .58, .64, .58, .9)
	}),
	icon("star", "Important", func(b *builder) { // звезда
		var pts []float64
		for i := 0; i < 10; i++ {
			r := .44
			if i%2 == 1 {
				r = .18
			}
			a := (-90 + 36*float64(i)) * math.Pi / 180
			pts = append(pts, .5+r*math.Cos(a), .54+r*math.Sin(a))
		}
		b.poly(true, pts...)
	}),
}

var byKey = func() map[string]*Icon {
	m := map[string]*Icon{}
	for i := range All {
		m[All[i].Key] = &All[i]
	}
	return m
}()

// Get — значок по ключу; nil, если ключ неизвестен (например, файл от более новой версии).
func Get(key string) *Icon { return byKey[key] }
