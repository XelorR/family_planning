package main

import (
	"math"
	"testing"
)

func TestDashes(t *testing.T) {
	if s := dashes(0, 0, 10, 0, nil); len(s) != 1 || s[0] != [4]float64{0, 0, 10, 0} {
		t.Fatal(s)
	}
	s := dashes(0, 0, 10, 0, []float64{1, 2})
	if len(s) != 4 || s[3][0] != 9 || s[3][2] != 10 {
		t.Fatal(s)
	}
	total := 0.0
	for _, d := range dashes(0, 0, 0, 7, []float64{2, 1}) {
		total += math.Abs(d[3] - d[1])
	}
	if total != 5 { // 2+2+1(обрезан)
		t.Fatal(total)
	}
	if dashes(1, 1, 1, 1, []float64{1, 1}) != nil {
		t.Fatal("нулевая длина")
	}
}
