package ntp

import (
	"bytes"
	"crypto/aes"
	"encoding/hex"
	"testing"
	"time"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A timestamp is read in the era nearest to now, on both sides of 2036.
func TestATimestampAndItsEra(t *testing.T) {
	for _, at := range []time.Time{
		time.Date(1972, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 26, 20, 14, 3, 123456789, time.UTC),
		time.Date(2036, 2, 7, 6, 28, 15, 999999999, time.UTC),
		time.Date(2036, 2, 7, 6, 28, 17, 1, time.UTC),
		time.Date(2090, 6, 1, 0, 0, 0, 5, time.UTC),
	} {
		for _, near := range []time.Time{at, at.AddDate(50, 0, 0), at.AddDate(-50, 0, 0)} {
			if got := Stamp(at).Time(near); !got.Equal(at) {
				t.Errorf("%v near %v: %v", at, near, got)
			}
		}
	}
	// RFC 5905's table: the Unix epoch, and the last second of era 0.
	if Stamp(time.Unix(0, 0))>>32 != 2208988800 || Stamp(time.Date(2036, 2, 7, 6, 28, 15, 0, time.UTC))>>32 != 0xffffffff {
		t.Error("the epoch is not NTP's")
	}
	if !Timestamp(0).Time(time.Now()).IsZero() {
		t.Error("no time is a time")
	}
}

// What is written is read back, extension fields and MAC included.
func TestAPacketIsReadBack(t *testing.T) {
	p := Packet{Leap: 1, Version: 4, Mode: ModeServer, Stratum: 2, Poll: 6, Precision: -24,
		RootDelay: 1500 * time.Millisecond, RootDispersion: 250 * time.Millisecond, Reference: [4]byte{10, 0, 0, 1},
		Updated: 1, Origin: 2, Receive: 3, Transmit: 4,
		Extensions: []Extension{{Type: 0x104, Body: bytes.Repeat([]byte{7}, 32)}, {Type: 0x204, Body: bytes.Repeat([]byte{8}, 24)}},
		MAC:        append([]byte{0, 0, 0, 9}, make([]byte, 20)...)}
	got, err := Read(p.Append(nil))
	if err != nil {
		t.Fatal(err)
	}
	if got.RootDelay != p.RootDelay || got.RootDispersion != p.RootDispersion || got.Leap != 1 || got.Version != 4 || got.Mode != ModeServer ||
		got.Poll != 6 || got.Precision != -24 || got.Transmit != 4 || got.Updated != 1 || got.Origin != 2 || got.Receive != 3 || got.Reference != p.Reference {
		t.Errorf("%+v", got)
	}
	if len(got.Extensions) != 2 || got.Extensions[1].Type != 0x204 || got.Extensions[1].at != header+36 || !bytes.Equal(got.MAC, p.MAC) {
		t.Errorf("%+v", got)
	}
	// Before version 4 a delay may be under zero, and all that follows is a MAC.
	p = Packet{Version: 3, RootDelay: -time.Second / 4, MAC: make([]byte, 68)}
	if got, err = Read(p.Append(nil)); err != nil || got.RootDelay != p.RootDelay || len(got.MAC) != 68 || got.Extensions != nil {
		t.Errorf("%+v, %v", got, err)
	}
	for _, n := range []int{0, 47, header + 2, header + 30} {
		if _, err := Read(append([]byte{4 << 3}, make([]byte, max(n-1, 0))...)); err == nil {
			t.Errorf("%d octets are a packet", n)
		}
	}
}

func FuzzRead(f *testing.F) {
	p := Packet{Version: 4, Extensions: []Extension{{Type: 1, Body: make([]byte, 24)}}}
	f.Add(p.Append(nil))
	f.Fuzz(func(t *testing.T, b []byte) {
		if p, err := Read(b); err == nil && !bytes.Equal(p.Append(nil)[:4], b[:4]) {
			t.Errorf("%x", b)
		}
	})
}

// RFC 4493, 4.
func TestCMAC(t *testing.T) {
	block, err := aes.NewCipher(unhex(t, "2b7e151628aed2a6abf7158809cf4f3c"))
	if err != nil {
		t.Fatal(err)
	}
	m := unhex(t, "6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e5130c81c46a35ce411e5fbc1191a0a52eff69f2445df4f9b17ad2b417be66c3710")
	for n, want := range map[int]string{0: "bb1d6929e95937287fa37d129b756746", 16: "070a16b46b4d4144f79bdd9dd04a287c",
		40: "dfa66747de9ae63030ca32611497c827", 64: "51f0bebf7e3b9d92fc49741779363cfe"} {
		if got := hex.EncodeToString(cmac(block, m[:n])); got != want {
			t.Errorf("%d octets: %s", n, got)
		}
	}
}

// RFC 5297, A.1 and A.2.
func TestSIV(t *testing.T) {
	for _, c := range []struct {
		key  string
		with []string
		text string
		want string
	}{
		{"fffefdfcfbfaf9f8f7f6f5f4f3f2f1f0f0f1f2f3f4f5f6f7f8f9fafbfcfdfeff", []string{"101112131415161718191a1b1c1d1e1f2021222324252627"},
			"112233445566778899aabbccddee", "85632d07c6e8f37f950acd320a2ecc9340c02b9690c4dc04daef7f6afe5c"},
		{"7f7e7d7c7b7a79787776757473727170404142434445464748494a4b4c4d4e4f",
			[]string{"00112233445566778899aabbccddeeffdeaddadadeaddadaffeeddccbbaa99887766554433221100", "102030405060708090a0", "09f911029d74e35bd84156c5635688c0"},
			"7468697320697320736f6d6520706c61696e7465787420746f20656e6372797074207573696e67205349562d414553",
			"7bdb6e3b432667eb06f4d14bff2fbd0fcb900f2fddbe404326601965c889bf17dba77ceb094fa663b7a3f748ba8af829ea64ad544a272e9c485b62a3fd5c0d"},
	} {
		s, err := newSIV(unhex(t, c.key))
		if err != nil {
			t.Fatal(err)
		}
		var with [][]byte
		for _, w := range c.with {
			with = append(with, unhex(t, w))
		}
		sealed := s.seal(unhex(t, c.text), with...)
		if got := hex.EncodeToString(sealed); got != c.want {
			t.Errorf("sealed %s", got)
		}
		if text, err := s.open(sealed, with...); err != nil || hex.EncodeToString(text) != c.text {
			t.Errorf("%x, %v", text, err)
		}
		sealed[3] ^= 1
		if _, err := s.open(sealed, with...); err == nil {
			t.Error("a broken seal is opened")
		}
	}
}

// A request signed with each kind is known with that key, and with no other.
func TestAKeySigns(t *testing.T) {
	for _, kind := range KeyKinds {
		text := "a secret of some length"
		if n := ciphers[kind]; n > 0 {
			text = "HEX:" + hex.EncodeToString(bytes.Repeat([]byte{5}, n))
		}
		k, err := ParseKey(7, kind, text)
		if err != nil {
			t.Fatal(kind, err)
		}
		for _, version := range []uint8{3, 4} {
			b := k.Sign((&Packet{Version: version, Mode: ModeClient, Transmit: 12}).Append(nil))
			p, err := Read(b)
			if err != nil || !k.Signed(b, &p) || len(p.Extensions) > 0 {
				t.Errorf("%s, version %d: %v %+v", kind, version, err, p)
			}
			other := Key{ID: 7, Kind: kind, Octets: bytes.Clone(k.Octets)}
			other.Octets[0]++
			if other.Signed(b, &p) {
				t.Errorf("%s: another key signs the same", kind)
			}
			b[40] ^= 1
			if k.Signed(b, &p) {
				t.Errorf("%s: a packet changed on its way is taken", kind)
			}
		}
	}
}

func TestAKeyAsItIsWritten(t *testing.T) {
	for text, want := range map[string]string{"HEX:0102": "\x01\x02", "ASCII:HEX:01": "HEX:01", " secret ": "secret",
		"00112233445566778899": "00112233445566778899", "0011223344556677889900": "\x00\x11\x22\x33\x44\x55\x66\x77\x88\x99\x00"} {
		if k, err := ParseKey(1, "MD5", text); err != nil || string(k.Octets) != want {
			t.Errorf("%q: %q, %v", text, k.Octets, err)
		}
	}
	for _, bad := range []struct {
		id         uint32
		kind, text string
	}{{0, "MD5", "a"}, {1, "MD5", ""}, {1, "MD4", "a"}, {1, "AES128", "short"}, {1, "SHA1", "HEX:xy"}} {
		if _, err := ParseKey(bad.id, bad.kind, bad.text); err == nil {
			t.Errorf("%+v is a key", bad)
		}
	}
}

func TestAKissIsInLetters(t *testing.T) {
	for r, want := range map[[4]byte]string{{'R', 'A', 'T', 'E'}: "RATE", {'G', 'P', 'S', 0}: "GPS", {10, 0, 0, 1}: "", {0, 'A', 0, 0}: ""} {
		if got := (&Packet{Reference: r, Mode: ModeServer}).Kiss(); got != want {
			t.Errorf("%v: %q", r, got)
		}
	}
	if got := (&Packet{Reference: [4]byte{'G', 'P', 'S'}, Stratum: 1}).Kiss(); got != "" {
		t.Errorf("a clock is a kiss: %q", got)
	}
}
