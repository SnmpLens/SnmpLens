package vitals

import "golang.org/x/sys/unix"

// System is what the system calls itself, "" when it does not say.
func System() string {
	v, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return ""
	}
	return "macOS " + v
}
