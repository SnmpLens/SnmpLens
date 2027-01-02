package vitals

import (
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	memoryOf         = kernel32.NewProc("K32GetProcessMemoryInfo")
	systemTimes      = kernel32.NewProc("GetSystemTimes")
	memoryStatus     = kernel32.NewProc("GlobalMemoryStatusEx")
	activeProcessors = kernel32.NewProc("GetActiveProcessorCount")
)

// memoryCounters is PROCESS_MEMORY_COUNTERS.
type memoryCounters struct {
	size, faults                             uint32
	peakWorkingSet, workingSet               uintptr
	peakPaged, paged, peakNonPaged, nonPaged uintptr
	pagefile, peakPagefile                   uintptr
}

// memoryState is MEMORYSTATUSEX.
type memoryState struct {
	size, load                                        uint32
	total, available, totalPage, availablePage        uint64
	totalVirtual, availableVirtual, availableExtended uint64
}

func span(f windows.Filetime) time.Duration {
	return time.Duration(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) * 100
}

func read(pid int) (Process, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return Process{PID: pid}, false
	}
	defer windows.CloseHandle(h)
	return readHandle(h, pid)
}

func readHandle(h windows.Handle, pid int) (Process, bool) {
	p := Process{PID: pid}
	// A handle can be had of one that has ended, while somebody else holds another.
	if s, err := windows.WaitForSingleObject(h, 0); err == nil && s == windows.WAIT_OBJECT_0 {
		return p, false
	}
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) == nil {
		p.CPU, p.Started = known(span(kernel)+span(user)), known(created.Nanoseconds()/1e6)
	}
	c := memoryCounters{}
	c.size = uint32(unsafe.Sizeof(c))
	if ok, _, _ := memoryOf.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.size)); ok != 0 {
		p.Memory = known(uint64(c.workingSet))
	}
	return p, true
}

func find() []Process {
	all, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(all)
	me, _ := owner(windows.GetCurrentProcessToken())
	var out []Process
	e := windows.ProcessEntry32{}
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(all, &e); err == nil; err = windows.Process32Next(all, &e) {
		if !ours(windows.UTF16ToString(e.ExeFile[:])) {
			continue
		}
		if p, ok := findOne(int(e.ProcessID), me); ok {
			out = append(out, p)
		}
	}
	return out
}

// findOne reads a process if it is this account's.
func findOne(pid int, me string) (Process, bool) {
	// PROCESS_QUERY_LIMITED_INFORMATION is refused of another account's, unless SnmpLens
	// runs as an administrator.
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return Process{}, false
	}
	defer windows.CloseHandle(h)
	var t windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &t) != nil {
		return Process{}, false
	}
	defer t.Close()
	if who, ok := owner(t); !ok || who != me {
		return Process{}, false
	}
	p, there := readHandle(h, pid)
	if !there {
		return p, false
	}
	if args, err := windows.DecomposeCommandLine(commandLine(h)); err == nil && len(args) > 0 {
		p.Mode = ModeOf(args[1:])
	} else {
		p.Mode = Command
	}
	return p, true
}

func owner(t windows.Token) (string, bool) {
	u, err := t.GetTokenUser()
	if err != nil {
		return "", false
	}
	return u.User.Sid.String(), true
}

// commandLine is how a process was started, "" when it cannot be known.
func commandLine(h windows.Handle) string {
	// A command line is 32 767 characters at most, after the structure that says where it is.
	// Words of eight bytes, since that structure holds a pointer.
	buf := make([]uint64, (2*32768+64)/8)
	size := uint32(len(buf) * 8)
	if windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), size, &size) != nil {
		return ""
	}
	return (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String()
}

func machine() Machine {
	m := Machine{Cores: runtime.NumCPU()}
	// Of every group of processors, and not of those this process may run on alone.
	if n, _, _ := activeProcessors.Call(0xffff); n > 0 {
		m.Cores = int(n)
	}
	var idle, kernel, user windows.Filetime
	if ok, _, _ := systemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); ok != 0 {
		total := span(kernel) + span(user) // the kernel's has the idle time in it
		m.Busy, m.Total = known(total-span(idle)), known(total)
	}
	s := memoryState{}
	s.size = uint32(unsafe.Sizeof(s))
	if ok, _, _ := memoryStatus.Call(uintptr(unsafe.Pointer(&s))); ok != 0 {
		m.Memory, m.Used = known(s.total), known(s.total-s.available)
	}
	return m
}

// Free is the room left for this account on the disk a directory is on.
func Free(dir string) (uint64, bool) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var available, total, free uint64
	if windows.GetDiskFreeSpaceEx(p, &available, &total, &free) != nil {
		return 0, false
	}
	return available, true
}
