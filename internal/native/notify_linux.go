package native

import (
	"os/exec"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"

	"SnmpLens/internal/windowid"
)

// The desktop's notification server, which a Flatpak may talk to
// (--talk-name=org.freedesktop.Notifications).
const (
	notifyName  = "org.freedesktop.Notifications"
	notifyPath  = "/org/freedesktop/Notifications"
	notifyIface = "org.freedesktop.Notifications"
)

// busNotifier tells the desktop through its notification server over the
// session bus, the freedesktop.org specification every Linux desktop serves.
type busNotifier struct {
	mu   sync.Mutex
	conn *dbus.Conn
	caps map[string]bool
	// sent are the notifications of this connection still shown, whose
	// default action raises the window.
	sent map[uint32]bool
}

func systemNotifier([]byte) notifier { return &busNotifier{} }

func (n *busNotifier) Notify(title, body string, sound bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.conn == nil {
		conn, err := dbus.ConnectSessionBus()
		if err != nil {
			return err
		}
		n.conn, n.caps, n.sent = conn, map[string]bool{}, map[uint32]bool{}
		var caps []string
		if conn.Object(notifyName, notifyPath).Call(notifyIface+".GetCapabilities", 0).Store(&caps) == nil {
			for _, c := range caps {
				n.caps[c] = true
			}
		}
		n.listen(conn)
	}
	// A server that reads markup in the body reads "<" as the start of a
	// tag: what the network wrote is shown as written.
	if n.caps["body-markup"] {
		body = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(body)
	}
	name := windowid.Name()
	hints := map[string]dbus.Variant{
		// The desktop file the notification is from: the launcher's icon and
		// name, and the application it raises.
		"desktop-entry": dbus.MakeVariant(name),
		"urgency":       dbus.MakeVariant(byte(1)),
	}
	if sound {
		if n.caps["sound"] {
			hints["sound-name"] = dbus.MakeVariant("dialog-warning")
		} else {
			playAlertSound()
		}
	}
	// A default action, so that a click comes back here and raises the
	// window: without one the desktop activates the desktop entry, which
	// starts another copy rather than showing this one.
	var id uint32
	err := n.conn.Object(notifyName, notifyPath).Call(notifyIface+".Notify", 0,
		"SnmpLens", uint32(0), name, title, body, []string{"default", "SnmpLens"}, hints, int32(-1)).Store(&id)
	if err != nil {
		// The next notification connects again: the bus may have restarted.
		n.conn.Close()
		n.conn = nil
		return err
	}
	if len(n.sent) >= 256 {
		clear(n.sent)
	}
	n.sent[id] = true
	return nil
}

// listen raises the window when one of its notifications is clicked, until
// the connection closes.
func (n *busNotifier) listen(conn *dbus.Conn) {
	if conn.AddMatchSignal(dbus.WithMatchObjectPath(notifyPath), dbus.WithMatchInterface(notifyIface)) != nil {
		return
	}
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	go func() {
		for sig := range signals {
			if len(sig.Body) < 2 {
				continue
			}
			id, _ := sig.Body[0].(uint32)
			n.mu.Lock()
			ours := n.sent[id]
			if sig.Name == notifyIface+".NotificationClosed" {
				delete(n.sent, id)
			}
			n.mu.Unlock()
			if !ours || sig.Name != notifyIface+".ActionInvoked" || sig.Body[1] != "default" {
				continue
			}
			if f := activateWindow.Load(); f != nil {
				(*f)()
			}
		}
	}()
}

// playAlertSound plays the desktop's warning sound where the notification
// server plays none, through libcanberra's player when it is installed:
// a sound is a nicety, never a failure.
func playAlertSound() {
	if path, err := exec.LookPath("canberra-gtk-play"); err == nil {
		cmd := exec.Command(path, "--id=dialog-warning")
		if cmd.Start() == nil {
			go func() { _ = cmd.Wait() }()
		}
	}
}
