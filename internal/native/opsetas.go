package native

import (
	"strings"

	"gioui.org/layout"

	"SnmpLens/pkg/mib"
)

// What the value of a SET goes as: a MAC address typed is six octets and not its letters, by
// what the MIB says of the object (mib.ObjectInfo.Typed; valuefield.go).

// setObject is what the MIBs say of the object the SET is for.
func (u *ui) setObject() mib.ObjectInfo {
	f, oid := &u.ops.set, strings.TrimSpace(u.ops.oid[opSet].Text())
	if f.about != oid || f.loads != u.mib.loads {
		f.about, f.loads = oid, u.mib.loads
		f.object, _ = u.app.DescribeObject(oid)
	}
	return f.object
}

// written is how the value goes as the form stands.
func (u *ui) written() setValue { return u.typedIn(&u.ops.set.value, u.setObject()) }

// setNote is under the value: what it goes as, or why it cannot.
func (u *ui) setNote() layout.Widget {
	return u.valueNote(&u.ops.set.value, u.setObject(), u.written())
}
