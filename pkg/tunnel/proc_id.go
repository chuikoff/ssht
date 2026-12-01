package tunnel

import "time"

// isRecordedProcess reports whether pid is still the process we launched at startedAt.
// shortcut: match is a wall-clock window (2 min early, 5 s late), not a kernel token. A PID recycled inside that window can still be mistaken for ours.
func isRecordedProcess(pid int, startedAt time.Time) bool {
	if pid <= 0 || startedAt.IsZero() || !isProcessAlive(pid) {
		return false
	}
	created, ok := processCreatedAt(pid)
	if !ok {
		return false
	}
	if created.Before(startedAt.Add(-2 * time.Minute)) {
		return false
	}
	if created.After(startedAt.Add(5 * time.Second)) {
		return false
	}
	return true
}
