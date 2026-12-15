package native

import (
	"fmt"
	"runtime"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"
)

var (
	user32                      = win.NewLazySystemDLL("user32.dll")
	procOpenClipboard           = user32.NewProc("OpenClipboard")
	procCloseClipboard          = user32.NewProc("CloseClipboard")
	procEmptyClipboard          = user32.NewProc("EmptyClipboard")
	procSetClipboardData        = user32.NewProc("SetClipboardData")
	procRegisterClipboardFormat = user32.NewProc("RegisterClipboardFormatW")

	kernel32          = win.NewLazySystemDLL("kernel32.dll")
	procGlobalAlloc   = kernel32.NewProc("GlobalAlloc")
	procGlobalFree    = kernel32.NewProc("GlobalFree")
	procGlobalLock    = kernel32.NewProc("GlobalLock")
	procGlobalUnlock  = kernel32.NewProc("GlobalUnlock")
	procRtlMoveMemory = kernel32.NewProc("RtlMoveMemory")
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x2
)

// writeRich puts the table on the clipboard as "HTML Format", which Word and
// Outlook paste as a table, and as text, in one opening of the clipboard.
func writeRich(markup, plain string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, err := win.UTF16PtrFromString("HTML Format")
	if err != nil {
		return err
	}
	format, _, err := procRegisterClipboardFormat.Call(uintptr(unsafe.Pointer(name)))
	if format == 0 {
		return fmt.Errorf("register the HTML clipboard format: %w", err)
	}
	text, err := win.UTF16FromString(plain)
	if err != nil {
		return err
	}
	// Another program may hold the clipboard for a moment.
	for i := 0; ; i++ {
		if r, _, err := procOpenClipboard.Call(0); r != 0 {
			break
		} else if i == 10 {
			return fmt.Errorf("open the clipboard: %w", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	if err := setClipboard(format, append(cfHTML(markup), 0)); err != nil {
		return err
	}
	return setClipboard(cfUnicodeText, unsafe.Slice((*byte)(unsafe.Pointer(&text[0])), len(text)*2))
}

// setClipboard hands the clipboard a copy of data in global memory, which the
// clipboard owns once it is set.
func setClipboard(format uintptr, data []byte) error {
	h, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if h == 0 {
		return fmt.Errorf("allocate the clipboard's copy: %w", err)
	}
	p, _, err := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("lock the clipboard's copy: %w", err)
	}
	procRtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	procGlobalUnlock.Call(h)
	if r, _, err := procSetClipboardData.Call(format, h); r == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("set the clipboard: %w", err)
	}
	return nil
}
