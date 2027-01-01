//go:build darwin && cgo

package vitals

/*
#include <errno.h>
#include <libproc.h>
#include <mach/mach.h>
#include <mach/mach_time.h>
#include <unistd.h>

// A process's time is counted in the units of the processor's own clock, which on an Apple
// processor is not a nanosecond.
static int oneProcess(int pid, uint32_t *uid, uint64_t *cpu, uint64_t *memory, int64_t *started) {
	struct proc_taskallinfo i;
	if (proc_pidinfo(pid, PROC_PIDTASKALLINFO, 0, &i, sizeof i) != (int)sizeof i) {
		return 0;
	}
	mach_timebase_info_data_t unit;
	if (mach_timebase_info(&unit) != KERN_SUCCESS || unit.denom == 0) {
		return 0;
	}
	*uid = i.pbsd.pbi_uid;
	*cpu = (i.ptinfo.pti_total_user + i.ptinfo.pti_total_system) * unit.numer / unit.denom;
	*memory = i.ptinfo.pti_resident_size;
	*started = (int64_t)i.pbsd.pbi_start_tvsec * 1000 + (int64_t)i.pbsd.pbi_start_tvusec / 1000;
	return 1;
}

// In ticks: what is asked of it is one over the other.
static int processors(uint64_t *busy, uint64_t *total) {
	host_cpu_load_info_data_t l;
	mach_msg_type_number_t n = HOST_CPU_LOAD_INFO_COUNT;
	mach_port_t host = mach_host_self();
	kern_return_t r = host_statistics(host, HOST_CPU_LOAD_INFO, (host_info_t)&l, &n);
	mach_port_deallocate(mach_task_self(), host);
	if (r != KERN_SUCCESS) {
		return 0;
	}
	*busy = (uint64_t)l.cpu_ticks[CPU_STATE_USER] + l.cpu_ticks[CPU_STATE_SYSTEM] + l.cpu_ticks[CPU_STATE_NICE];
	*total = *busy + l.cpu_ticks[CPU_STATE_IDLE];
	return 1;
}

// What Activity Monitor calls used: the applications', the system's, and what is compressed.
static int memoryUsed(uint64_t *used) {
	vm_statistics64_data_t v;
	mach_msg_type_number_t n = HOST_VM_INFO64_COUNT;
	mach_port_t host = mach_host_self();
	kern_return_t r = host_statistics64(host, HOST_VM_INFO64, (host_info64_t)&v, &n);
	mach_port_deallocate(mach_task_self(), host);
	if (r != KERN_SUCCESS) {
		return 0;
	}
	uint64_t pages = (uint64_t)v.internal_page_count + v.wire_count + v.compressor_page_count;
	if (pages > v.purgeable_count) {
		pages -= v.purgeable_count;
	}
	*used = pages * (uint64_t)sysconf(_SC_PAGESIZE);
	return 1;
}
*/
import "C"

import (
	"os"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func read(pid int) (Process, bool) {
	p, _, there := readOwned(pid)
	return p, there
}

func readOwned(pid int) (Process, int, bool) {
	p := Process{PID: pid}
	var uid C.uint32_t
	var cpu, memory C.uint64_t
	var started C.int64_t
	if C.oneProcess(C.int(pid), &uid, &cpu, &memory, &started) == 0 {
		return p, 0, false
	}
	p.CPU, p.Memory, p.Started = known(time.Duration(cpu)), known(uint64(memory)), known(int64(started))
	return p, int(uid), true
}

func find() []Process {
	n := int(C.proc_listallpids(nil, 0))
	if n <= 0 {
		return nil
	}
	pids := make([]C.int, n+64) // some may begin meanwhile
	n = int(C.proc_listallpids(unsafe.Pointer(&pids[0]), C.int(len(pids))*C.int(unsafe.Sizeof(pids[0]))))
	var out []Process
	for _, pid := range pids[:max(min(n, len(pids)), 0)] {
		var path [C.PROC_PIDPATHINFO_MAXSIZE]C.char
		if C.proc_pidpath(pid, unsafe.Pointer(&path[0]), C.uint32_t(len(path))) <= 0 || !ours(C.GoString(&path[0])) {
			continue
		}
		p, uid, there := readOwned(int(pid))
		if !there || uid != os.Getuid() {
			continue
		}
		p.Mode = Command
		if b, err := unix.SysctlRaw("kern.procargs2", int(pid)); err == nil {
			if args := argumentsIn(b); len(args) > 0 {
				p.Mode = ModeOf(args[1:])
			}
		}
		out = append(out, p)
	}
	return out
}

func machine() Machine {
	m := Machine{Cores: runtime.NumCPU()}
	var busy, total, used C.uint64_t
	if C.processors(&busy, &total) != 0 {
		m.Busy, m.Total = known(time.Duration(busy)), known(time.Duration(total))
	}
	if v, err := unix.SysctlUint64("hw.memsize"); err == nil {
		m.Memory = known(v)
	}
	if C.memoryUsed(&used) != 0 {
		m.Used = known(uint64(used))
	}
	return m
}
