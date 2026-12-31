//go:build !linux && !android && !windows

package procstart

import "time"

func osStart() (time.Time, bool) { return time.Time{}, false }
