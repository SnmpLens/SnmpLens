//go:build (!linux && !darwin && !windows) || (darwin && !cgo)

package vitals

import "runtime"

// Nothing is said where the system is not one SnmpLens knows how to ask, a browser's page
// among them.

func read(pid int) (Process, bool) { return Process{PID: pid}, false }
func find() []Process              { return nil }
func machine() Machine             { return Machine{Cores: runtime.NumCPU()} }
