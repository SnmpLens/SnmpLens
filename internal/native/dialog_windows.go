package native

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	gioapp "gioui.org/app"
	win "golang.org/x/sys/windows"
)

// The common item dialog, Vista's and every Windows' since: IFileOpenDialog
// for files and folders, IFileSaveDialog to save, both IFileDialog, called
// through their vtables. Wails's own dialogs are the same interfaces.
var (
	ole32                = win.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")

	clsidFileOpenDialog = win.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	clsidFileSaveDialog = win.GUID{Data1: 0xC0B4E2F3, Data2: 0xBA21, Data3: 0x4773, Data4: [8]byte{0x8D, 0xBA, 0x33, 0x5E, 0xC9, 0x46, 0xEB, 0x8B}}
	iidFileOpenDialog   = win.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidFileSaveDialog   = win.GUID{Data1: 0x84BCCD23, Data2: 0x5FDE, Data3: 0x4CDB, Data4: [8]byte{0xAE, 0xA4, 0xAF, 0x64, 0xB8, 0x3D, 0x78, 0xAB}}
)

const (
	clsctxInprocServer = 0x1
	coinitApartment    = 0x2
	coinitNoOLE1DDE    = 0x4

	fosOverwritePrompt  = 0x2
	fosNoChangeDir      = 0x8
	fosPickFolders      = 0x20
	fosForceFileSystem  = 0x40
	fosAllowMultiSelect = 0x200
	fosPathMustExist    = 0x800
	fosFileMustExist    = 0x1000

	sigdnFileSysPath = 0x80058000
	// errCancelled is HRESULT_FROM_WIN32(ERROR_CANCELLED): the dialog was
	// dismissed.
	errCancelled = 0x800704C7
	sFalse       = 1
)

// The vtable slots called: IUnknown's, then IModalWindow::Show, then
// IFileDialog's in their order, then IFileOpenDialog::GetResults.
const (
	vRelease             = 2
	vShow                = 3
	vSetFileTypes        = 4
	vSetOptions          = 9
	vGetOptions          = 10
	vSetFileName         = 15
	vSetTitle            = 17
	vGetResult           = 20
	vSetDefaultExtension = 22
	vGetResults          = 27

	// IShellItem::GetDisplayName, IShellItemArray::GetCount and GetItemAt.
	vGetDisplayName = 5
	vGetCount       = 7
	vGetItemAt      = 8
)

// viewHWND is the window's handle, which owns a dialog so that the dialog is
// modal to it; 0 before the window has one.
var viewHWND atomic.Uintptr

// takeView keeps the window's handle as Gio gives it.
func takeView(e gioapp.ViewEvent) { viewHWND.Store(handleOf(e)) }

func handleOf(e gioapp.ViewEvent) uintptr {
	v, _ := e.(gioapp.Win32ViewEvent)
	return v.HWND
}

// vcall calls slot i of a COM object's vtable.
func vcall(obj unsafe.Pointer, i int, args ...uintptr) uint32 {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, uintptr(i)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return uint32(r)
}

func hresult(what string, hr uint32) error {
	if int32(hr) >= 0 {
		return nil
	}
	return fmt.Errorf("%s: %w", what, syscall.Errno(hr))
}

// chooseFiles shows the common item dialog on a thread of its own, COM's
// apartment for as long as it is open.
func chooseFiles(c choice) ([]string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	switch err := win.CoInitializeEx(0, coinitApartment|coinitNoOLE1DDE); {
	case err == nil, errors.Is(err, syscall.Errno(sFalse)):
		defer win.CoUninitialize()
	default:
		// The thread already belongs to another apartment: the dialog works
		// in it all the same.
	}

	clsid, iid := &clsidFileOpenDialog, &iidFileOpenDialog
	if c.save {
		clsid, iid = &clsidFileSaveDialog, &iidFileSaveDialog
	}
	var dlg unsafe.Pointer
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&dlg)))
	if err := hresult("create the file dialog", uint32(hr)); err != nil {
		return nil, err
	}
	defer vcall(dlg, vRelease)

	var opts uint32
	if err := hresult("read the dialog's options", vcall(dlg, vGetOptions, uintptr(unsafe.Pointer(&opts)))); err != nil {
		return nil, err
	}
	opts |= fosForceFileSystem | fosNoChangeDir | fosPathMustExist
	switch {
	case c.save:
		opts |= fosOverwritePrompt
	case c.directory:
		opts |= fosPickFolders
	default:
		opts |= fosFileMustExist
		if c.multiple {
			opts |= fosAllowMultiSelect
		}
	}
	if err := hresult("set the dialog's options", vcall(dlg, vSetOptions, uintptr(opts))); err != nil {
		return nil, err
	}

	// Every string handed to the dialog is kept alive until it returns.
	var keep [][]uint16
	wide := func(s string) uintptr {
		w, err := win.UTF16FromString(s)
		if err != nil {
			w = []uint16{0}
		}
		keep = append(keep, w)
		return uintptr(unsafe.Pointer(&w[0]))
	}
	if c.title != "" {
		vcall(dlg, vSetTitle, wide(c.title))
	}
	if c.save && c.name != "" {
		vcall(dlg, vSetFileName, wide(c.name))
	}
	if !c.directory && len(c.filters) > 0 {
		// COMDLG_FILTERSPEC: a name and its patterns, "*.csv;*.txt".
		type filterSpec struct{ name, spec uintptr }
		specs := make([]filterSpec, 0, len(c.filters))
		for _, f := range c.filters {
			if ps := patternsOf(f); len(ps) > 0 {
				specs = append(specs, filterSpec{wide(f.DisplayName), wide(strings.Join(ps, ";"))})
			}
		}
		if len(specs) > 0 {
			vcall(dlg, vSetFileTypes, uintptr(len(specs)), uintptr(unsafe.Pointer(&specs[0])))
			defer runtime.KeepAlive(specs)
		}
		// A name typed without an extension takes the first filter's.
		if c.save {
			if exts := extensionsOf(c.filters[0]); len(exts) > 0 {
				vcall(dlg, vSetDefaultExtension, wide(exts[0]))
			}
		}
	}
	defer runtime.KeepAlive(keep)

	if hr := vcall(dlg, vShow, viewHWND.Load()); hr == errCancelled {
		return nil, nil
	} else if err := hresult("show the file dialog", hr); err != nil {
		return nil, err
	}

	if c.multiple && !c.save && !c.directory {
		var items unsafe.Pointer
		if err := hresult("read the files chosen", vcall(dlg, vGetResults, uintptr(unsafe.Pointer(&items)))); err != nil {
			return nil, err
		}
		defer vcall(items, vRelease)
		var n uint32
		if err := hresult("count the files chosen", vcall(items, vGetCount, uintptr(unsafe.Pointer(&n)))); err != nil {
			return nil, err
		}
		paths := make([]string, 0, n)
		for i := uint32(0); i < n; i++ {
			var item unsafe.Pointer
			if err := hresult("read a file chosen", vcall(items, vGetItemAt, uintptr(i), uintptr(unsafe.Pointer(&item)))); err != nil {
				return nil, err
			}
			p, err := pathOf(item)
			vcall(item, vRelease)
			if err != nil {
				return nil, err
			}
			paths = append(paths, p)
		}
		return paths, nil
	}
	var item unsafe.Pointer
	if err := hresult("read the file chosen", vcall(dlg, vGetResult, uintptr(unsafe.Pointer(&item)))); err != nil {
		return nil, err
	}
	defer vcall(item, vRelease)
	p, err := pathOf(item)
	if err != nil {
		return nil, err
	}
	return []string{p}, nil
}

// pathOf is an IShellItem's path in the file system.
func pathOf(item unsafe.Pointer) (string, error) {
	var name *uint16
	if err := hresult("read the path chosen", vcall(item, vGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name)))); err != nil {
		return "", err
	}
	defer win.CoTaskMemFree(unsafe.Pointer(name))
	return win.UTF16PtrToString(name), nil
}
