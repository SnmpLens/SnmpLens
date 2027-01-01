//go:build linux

package screenreader

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
)

// Orca, and what any desktop starts as a screen reader, sets ScreenReaderEnabled
// on the accessibility bus's launcher, which answers on the session bus: the
// property GTK 4 reads for the same question. A Flatpak may read it only if its
// manifest says so (--talk-name=org.a11y.Bus).
const (
	busName      = "org.a11y.Bus"
	objectPath   = "/org/a11y/bus"
	statusIface  = "org.a11y.Status"
	readerOnProp = "ScreenReaderEnabled"
)

// asked bounds the question: the launcher is started on demand, and a desktop
// with none must not hold the window up.
const asked = time.Second

func active() bool {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), asked)
	defer cancel()
	var on dbus.Variant
	err = conn.Object(busName, objectPath).
		CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, statusIface, readerOnProp).
		Store(&on)
	if err != nil {
		return false
	}
	return enabled(on)
}

// enabled reads the property's value: a boolean, and anything else is no.
func enabled(v dbus.Variant) bool {
	b, ok := v.Value().(bool)
	return ok && b
}
