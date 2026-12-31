package procstart

import (
	"testing"
	"time"
)

func TestTime(t *testing.T) {
	st, fromOS := Time()
	age := time.Since(st)
	if !fromOS || age < 0 || age > time.Minute {
		t.Fatalf("start=%v fromOS=%v age=%v", st, fromOS, age)
	}
}
