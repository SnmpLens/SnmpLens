package native

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	toast "git.sr.ht/~jackmordaunt/go-toast/v2"
	"git.sr.ht/~jackmordaunt/go-toast/v2/tmpl"
	"git.sr.ht/~jackmordaunt/go-toast/v2/wintoast"
	syswin "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// toastNotifier tells the desktop through the Windows Runtime's toasts, as
// Wails tells it for the webview: under the executable's name, with the
// activator the webview registered for it, so the two windows are one
// application in the notification settings and a toast clicked reaches
// whichever is running. Never through go-toast's PowerShell fallback, which
// writes the toast into a script: Wails 2.17 left it out for that reason.
type toastNotifier struct {
	once  sync.Once
	icon  []byte
	appID string
	err   error
}

// systemNotifier shows icon, the application's artwork in PNG, beside what
// it says.
func systemNotifier(icon []byte) notifier { return &toastNotifier{icon: icon} }

// activatorKey is where Windows reads which COM class a toast clicked
// activates, and where Wails keeps the GUID it registered.
const activatorKey = `Software\Classes\AppUserModelId\`

func (n *toastNotifier) register() {
	exe, err := os.Executable()
	if err != nil {
		n.err = err
		return
	}
	n.appID = filepath.Base(exe)
	guid := ""
	if k, err := registry.OpenKey(registry.CURRENT_USER, activatorKey+n.appID, registry.QUERY_VALUE); err == nil {
		guid, _, _ = k.GetStringValue("CustomActivator")
		k.Close()
	}
	if guid == "" {
		if guid, err = newGUID(); err != nil {
			n.err = err
			return
		}
	}
	// A toast clicked brings the window to the front, as the tray does.
	wintoast.SetActivationCallback(func(_, _ string, _ []wintoast.UserData) {
		if f := activateWindow.Load(); f != nil {
			(*f)()
		}
	})
	// The icon where the webview puts its own, which it extracts from the
	// executable: the two windows show one, written by whichever came first.
	iconPath := filepath.Join(os.TempDir(), n.appID+guid+".png")
	if _, err := os.Stat(iconPath); err != nil && len(n.icon) > 0 {
		if os.WriteFile(iconPath, n.icon, 0o644) != nil {
			iconPath = ""
		}
	}
	n.err = wintoast.SetAppData(wintoast.AppData{AppID: n.appID, GUID: guid, ActivationExe: exe, IconPath: iconPath})
}

func (n *toastNotifier) Notify(title, body string, sound bool) error {
	n.once.Do(n.register)
	if n.err != nil {
		return n.err
	}
	t := toast.Notification{
		AppID: n.appID, Title: title, Body: body,
		ActivationType: toast.Foreground, ActivationArguments: "DEFAULT_ACTION",
		Duration: toast.Short, Audio: toast.Default,
	}
	var xml bytes.Buffer
	if err := tmpl.XMLTemplate.Execute(&xml, t); err != nil {
		return err
	}
	if sound {
		// The webview's alert sound beside the toast's own: the system's
		// warning, as MessageBeep plays it.
		_, _, _ = messageBeep.Call(0x30) // MB_ICONEXCLAMATION
	}
	return wintoast.Push(n.appID, xml.String())
}

var messageBeep = syswin.NewLazySystemDLL("user32.dll").NewProc("MessageBeep")

// newGUID is a random GUID in the registry's braces.
func newGUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("{%x-%x-%x-%x-%x}", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
