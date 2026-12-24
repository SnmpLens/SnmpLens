package snmp

import "testing"

func TestALinkTrapSaysWhichInterface(t *testing.T) {
	for _, c := range []struct {
		name string
		oids []string
		want string
	}{
		{"RFC 2863's", []string{".1.3.6.1.2.1.1.3.0", ".1.3.6.1.2.1.2.2.1.1.12", ".1.3.6.1.2.1.2.2.1.7.12"}, "12"},
		{"Cisco's, ifDescr first", []string{"1.3.6.1.2.1.2.2.1.2.10101"}, "10101"},
		{"none", []string{".1.3.6.1.2.1.1.3.0"}, ""},
		{"the column alone", []string{".1.3.6.1.2.1.2.2.1.1"}, ""},
	} {
		var vars []Result
		for _, o := range c.oids {
			vars = append(vars, Result{Oid: o})
		}
		if got := ifIndexIn(vars); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
