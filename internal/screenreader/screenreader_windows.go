//go:build windows

package screenreader

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// NVDA and JAWS set SPI_SETSCREENREADER while they run, which is what Windows
// offers an application to ask. Narrator does not, and nothing says that it
// runs: whoever uses it is given the window that was chosen, which answers it
// when it asks (internal/native/a11y).
var systemParametersInfo = windows.NewLazySystemDLL("user32.dll").NewProc("SystemParametersInfoW")

const spiGetScreenReader = 0x0046

func active() bool {
	var on int32 // BOOL
	r, _, _ := systemParametersInfo.Call(spiGetScreenReader, 0, uintptr(unsafe.Pointer(&on)), 0)
	return r != 0 && on != 0
}
