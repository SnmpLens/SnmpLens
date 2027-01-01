package textual

import (
	"math"
	"testing"
	"time"
)

func TestATextIsRead(t *testing.T) {
	for _, c := range []struct {
		sent, want string
		ok         bool
	}{
		{"", "", true},
		{"core-sw-01", "core-sw-01", true},
		{"two\r\nlines", "two\r\nlines", true},
		{"Café", "Café", true},
		{"printer\x00", "printer", true},
		{"\x00\x00", "", true},
		{"b\xe2timent 3, r\xe9seau", "bâtiment 3, réseau", true},
		{"21\xb0C", "21°C", true},
		{"a\x00b", "", false},
		{"\x07", "", false},
		{"\xd6\xd0\xb9\xfa", "", false}, // GBK
		{"\x80uro", "", false},          // Windows-1252
		{"co\xadop", "", false},         // a hyphen nobody sees
		{"\x00\x1a\x2b", "", false},
	} {
		if got, ok := Text([]byte(c.sent)); got != c.want || ok != c.ok {
			t.Errorf("%q is read %q %v, not %q %v", c.sent, got, ok, c.want, c.ok)
		}
	}
}

func TestADateIsRead(t *testing.T) {
	for _, c := range []struct {
		sent []byte
		want string
	}{
		{[]byte{0x07, 0xe6, 12, 31, 12, 0, 0, 0}, "2022-12-31 12:00:00"},
		{[]byte{0x07, 0xe6, 12, 31, 23, 59, 60, 5}, "2022-12-31 23:59:60.5"},
		{[]byte{0x07, 0xeb, 1, 1, 9, 5, 3, 0, '+', 1, 0}, "2027-01-01 09:05:03 +01:00"},
		{[]byte{0x07, 0xeb, 1, 1, 9, 5, 3, 0, '-', 3, 30}, "2027-01-01 09:05:03 -03:30"},
		{[]byte{0x07, 0xeb, 1, 1, 9, 5, 3, 0, '-', 0, 0}, "2027-01-01 09:05:03 UTC"},
	} {
		if d, ok := ReadDate(c.sent); !ok || d.String() != c.want {
			t.Errorf("% x is read %q %v, not %q", c.sent, d, ok, c.want)
		}
	}
	for _, b := range [][]byte{nil, make([]byte, 8), make([]byte, 11), {0x07, 0xe6, 12, 31}, {0x07, 0xe6, 13, 1, 0, 0, 0, 0},
		{0x07, 0xe6, 2, 29, 0, 0, 0, 0}, {0x07, 0xe6, 2, 2, 24, 0, 0, 0}, {0x07, 0xe6, 2, 2, 2, 0, 0, 10}, {0x07, 0xe6, 2, 2, 2, 0, 0, 0, ' ', 1, 0}} {
		if d, ok := ReadDate(b); ok {
			t.Errorf("% x is read %s", b, d)
		}
	}
	d, _ := ReadDate([]byte{0x07, 0xeb, 1, 1, 0, 30, 0, 5, '+', 1, 0})
	if want := time.Date(2026, 12, 31, 23, 30, 0, int(time.Second/2), time.UTC); !d.In(time.Local).Equal(want) {
		t.Errorf("it is %v, not %v", d.In(time.Local), want)
	}
}

func FuzzOctets(f *testing.F) {
	f.Add([]byte{0x07, 0xe6, 12, 31, 12, 0, 0, 0})
	f.Add([]byte("Caf\xe9\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if s, ok := Text(b); ok && !Printable([]byte(s)) {
			t.Errorf("% x is read %q", b, s)
		}
		if d, ok := ReadDate(b); ok && d.In(time.UTC).IsZero() && d.Year > 1 {
			t.Errorf("% x is read %s", b, d)
		}
	})
}

func TestADateIsReadBack(t *testing.T) {
	for _, b := range [][]byte{{0x07, 0xe6, 12, 31, 23, 59, 60, 5}, {0x07, 0xeb, 1, 1, 9, 5, 3, 0, '+', 1, 0}, {0x07, 0xeb, 1, 1, 9, 5, 3, 7, '-', 3, 30}, {0x07, 0xeb, 1, 1, 9, 5, 3, 0, '+', 0, 0}} {
		d, _ := ReadDate(b)
		if got, ok := ParseDate(d.String()); !ok || string(got) != string(b) {
			t.Errorf("%s is read back % x %v, not % x", d, got, ok, b)
		}
	}
	for _, s := range []string{"", "2027-01-01", "2027-01-01 09:05", "2027-13-01 09:05:03", "2027-01-01 09:05:03 +25:00", "2027-01-01 09:05:03 CET", "01/02/2027 09:05:03", "2027-01-01 09:05:03.25"} {
		if b, ok := ParseDate(s); ok {
			t.Errorf("%q is read % x", s, b)
		}
	}
}

// A length of time is read as it is written, and in the ways people write one.
func TestASpanIsReadBack(t *testing.T) {
	for text, want := range map[string]uint32{
		"00:05:30": 33000, "0:5:3": 30300, "1d 02:30:00": 9540000, "1 day, 2:30:00": 9540000, "100:00:00": 36000000, "00:00:01.25": 125, "00:00:01,5": 150,
		"5m 30s": 33000, "1D 2H": 9360000, "90s": 9000, "1.5s": 150, "2h30m": 900000, "5 min": 30000,
	} {
		if got, ok := ParseSpan(text); !ok || got != want {
			t.Errorf("%q is %d, %v", text, got, ok)
		}
	}
	for _, text := range []string{"", "33000", "5:30", "00:60:00", "00:00:60", "-1s", "500d 00:00:00", "30s 5m", "tomorrow", "1d 2"} {
		if got, ok := ParseSpan(text); ok {
			t.Errorf("%q is %d", text, got)
		}
	}
	for _, ticks := range []uint32{0, 1, 99, 100, 33000, 8640000, 9540025, math.MaxUint32} {
		if got, ok := ParseSpan(SpanText(ticks)); !ok || got != ticks {
			t.Errorf("%d is written %q, which is %d", ticks, SpanText(ticks), got)
		}
	}
}
