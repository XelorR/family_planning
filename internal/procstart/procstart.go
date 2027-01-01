// Package procstart reports when the OS started the process, to honestly measure
// cold start "to first frame", including loading the binary and the Go runtime.
package procstart

import "time"

// initTime is the fallback: the package initialization time (slightly after process start).
var initTime = time.Now()

// Time returns the process start time and true if it came from the OS.
func Time() (time.Time, bool) {
	if t, ok := osStart(); ok {
		return t, true
	}
	return initTime, false
}
