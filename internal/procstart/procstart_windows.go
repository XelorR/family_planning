//go:build windows

package procstart

import (
	"syscall"
	"time"
)

func osStart() (time.Time, bool) {
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		return time.Time{}, false
	}
	var c, e, k, u syscall.Filetime
	if err := syscall.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return time.Time{}, false
	}
	return time.Unix(0, c.Nanoseconds()), true
}
