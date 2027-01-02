package vitals

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// proc is where the kernel says all this. A test has one of its own.
var proc = "/proc"

// tick is the unit the kernel counts a process's time in, 100 a second wherever Go runs.
const tick = 10 * time.Millisecond

func read(pid int) (Process, bool) {
	p := Process{PID: pid}
	dir := filepath.Join(proc, strconv.Itoa(pid))
	b, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return p, false
	}
	// The name is between brackets and may hold any character, one of them included.
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	number := func(i int) (int64, bool) {
		if i >= len(f) {
			return 0, false
		}
		v, err := strconv.ParseInt(f[i], 10, 64)
		return v, err == nil
	}
	user, a := number(11)
	system, b2 := number(12)
	if a && b2 {
		p.CPU = known(time.Duration(user+system) * tick)
	}
	if v, ok := number(19); ok {
		if boot, ok := booted(); ok {
			p.Started = known(boot*1000 + v*tick.Milliseconds())
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "statm")); err == nil {
		if f := strings.Fields(string(b)); len(f) > 1 {
			if v, err := strconv.ParseUint(f[1], 10, 64); err == nil {
				p.Memory = known(v * uint64(os.Getpagesize()))
			}
		}
	}
	return p, true
}

// booted is when the computer was started, in seconds since 1970.
func booted() (int64, bool) {
	b, err := os.ReadFile(filepath.Join(proc, "stat"))
	if err != nil {
		return 0, false
	}
	_, rest, ok := strings.Cut(string(b), "\nbtime ")
	line, _, _ := strings.Cut(rest, "\n")
	v, err := strconv.ParseInt(strings.TrimSpace(line), 10, 64)
	return v, ok && err == nil
}

func find() []Process {
	all, err := os.ReadDir(proc)
	if err != nil {
		return nil
	}
	var out []Process
	for _, e := range all {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(proc, e.Name())
		info, err := os.Stat(dir)
		if err != nil {
			continue
		}
		if s, ok := info.Sys().(*syscall.Stat_t); !ok || int(s.Uid) != os.Getuid() {
			continue // somebody else's
		}
		if exe, err := os.Readlink(filepath.Join(dir, "exe")); err != nil || !ours(exe) {
			continue
		}
		line, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || len(line) == 0 {
			continue
		}
		p, there := read(pid)
		if !there {
			continue
		}
		p.Mode = ModeOf(strings.Split(strings.TrimSuffix(string(line), "\x00"), "\x00")[1:])
		out = append(out, p)
	}
	return out
}

func machine() Machine {
	var m Machine
	if b, err := os.ReadFile(filepath.Join(proc, "stat")); err == nil {
		for line := range strings.Lines(string(b)) {
			f := strings.Fields(line)
			if len(f) == 0 || !strings.HasPrefix(f[0], "cpu") {
				break
			}
			if f[0] != "cpu" {
				m.Cores++
				continue
			}
			// user nice system idle iowait irq softirq steal: what a guest has is in user.
			var total, idle uint64
			for i, s := range f[1:min(len(f), 9)] {
				v, err := strconv.ParseUint(s, 10, 64)
				if err != nil {
					continue
				}
				total += v
				if i == 3 || i == 4 {
					idle += v
				}
			}
			m.Busy, m.Total = known(time.Duration(total-idle)*tick), known(time.Duration(total)*tick)
		}
	}
	if b, err := os.ReadFile(filepath.Join(proc, "meminfo")); err == nil {
		of := func(name string) *uint64 {
			for line := range strings.Lines(string(b)) {
				if f := strings.Fields(line); len(f) > 1 && f[0] == name {
					if v, err := strconv.ParseUint(f[1], 10, 64); err == nil {
						return known(v * 1024)
					}
				}
			}
			return nil
		}
		total, available := of("MemTotal:"), of("MemAvailable:")
		m.Memory = total
		if total != nil && available != nil && *available <= *total {
			m.Used = known(*total - *available)
		}
	}
	return m
}
