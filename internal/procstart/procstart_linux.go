//go:build linux || android

package procstart

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Field 22 of /proc/self/stat is the start time in ticks since boot; USER_HZ on Linux/Android is 100.
func osStart() (time.Time, bool) {
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return time.Time{}, false
	}
	s := string(stat)
	i := strings.LastIndexByte(s, ')') // the process name may contain spaces
	if i < 0 {
		return time.Time{}, false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 { // after ')' field 3 has index 0, so field 22 has index 19
		return time.Time{}, false
	}
	ticks, err := strconv.ParseFloat(f[19], 64)
	if err != nil {
		return time.Time{}, false
	}
	up, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Time{}, false
	}
	uf := strings.Fields(string(up))
	if len(uf) == 0 {
		return time.Time{}, false
	}
	uptime, err := strconv.ParseFloat(uf[0], 64)
	if err != nil {
		return time.Time{}, false
	}
	age := uptime - ticks/100
	if age < 0 || age > 3600 {
		return time.Time{}, false
	}
	return time.Now().Add(-time.Duration(age * float64(time.Second))), true
}
