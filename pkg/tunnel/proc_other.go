//go:build !windows && !linux && !darwin

package tunnel

import "time"

func processCreatedAt(pid int) (time.Time, bool) {
	return time.Time{}, false
}
