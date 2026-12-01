//go:build linux

package tunnel

import (
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func processCreatedAt(pid int) (time.Time, bool) {
	if pid <= 0 {
		return time.Time{}, false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return time.Time{}, false
	}
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 || end+2 >= len(b) {
		return time.Time{}, false
	}
	fields := strings.Fields(string(b[end+2:]))
	// Field 22 of stat is starttime, in clock ticks since boot. After comm it is index 19.
	if len(fields) < 20 {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	clk, err := unix.Sysconf(unix.SC_CLK_TCK)
	if err != nil || clk <= 0 {
		return time.Time{}, false
	}
	boot, ok := linuxBootUnix()
	if !ok {
		return time.Time{}, false
	}
	sec := boot + ticks/clk
	nsec := (ticks % clk) * (int64(time.Second) / clk)
	return time.Unix(sec, nsec), true
}

func linuxBootUnix() (int64, bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(line, "btime ") {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "btime ")), 10, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	}
	return 0, false
}
