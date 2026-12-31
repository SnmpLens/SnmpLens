package compare

import "testing"

func TestWhatIsADevicesOwnIsNoDifference(t *testing.T) {
	for _, c := range []struct {
		typA, a, typB, b string
		want             bool
	}{
		{"Integer", "1", "Integer", "2", true},
		{"Integer", "1", "Integer", "1", false},
		{"Counter32", "1", "Counter32", "2", false},
		{"Counter64", "1", "Counter64", "2", false},
		{"TimeTicks", "100", "TimeTicks", "200", false},
		{"Gauge32", "100000000", "Gauge32", "1000000000", true},
		{"OctetString", "02:00:00:00:00:01", "OctetString", "02:00:00:00:00:02", false},
		// A loopback has no address of a card, which is no difference either.
		{"OctetString", "02:00:00:00:00:01", "OctetString", "", false},
		{"OctetString", "", "OctetString", "uplink", true},
		// Eight octets are no address of a card.
		{"OctetString", "02:00:00:00:00:01:02:03", "OctetString", "02:00:00:00:00:01:02:04", true},
	} {
		if got := Differ(c.typA, c.a, c.typB, c.b); got != c.want {
			t.Errorf("%s %q and %s %q: %v", c.typA, c.a, c.typB, c.b, got)
		}
		if Differ(c.typB, c.b, c.typA, c.a) != c.want {
			t.Errorf("%q and %q: not the same the other way round", c.b, c.a)
		}
	}
}

func TestRowsAreTheSameByNameOnlyWhenNamesTellThemApart(t *testing.T) {
	for name, c := range map[string]struct {
		devices [][]string
		want    bool
	}{
		"one model":            {[][]string{{"Gi0/1", "Gi0/2"}, {"Gi0/1", "Gi0/2"}}, true},
		"numbered another way": {[][]string{{"Gi0/1", "Gi0/2"}, {"Vlan1", "Gi0/2"}}, true},
		"two makers":           {[][]string{{"Gi0/1", "Gi0/2"}, {"1", "2"}}, false},
		"called twice alike":   {[][]string{{"port", "port"}, {"port", "other"}}, false},
		"one without a name":   {[][]string{{"Gi0/1", ""}, {"Gi0/1", "Gi0/2"}}, false},
		"nothing":              {[][]string{{}, {}}, false},
		"three, two alike":     {[][]string{{"1", "2"}, {"lo", "eth0"}, {"eth0"}}, true},
	} {
		if got := ByName(c.devices); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
