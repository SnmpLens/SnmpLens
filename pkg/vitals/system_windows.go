package vitals

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// System is what the system calls itself, "" when it does not say. By its build, since
// Windows 11 says that it is 10.
func System() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("Windows, build %d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}
