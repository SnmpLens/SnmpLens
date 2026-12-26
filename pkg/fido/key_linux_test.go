package fido

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// What devices say they are, as the kernel gives it: a YubiKey's first interface is a
// keyboard and its second the key.
func TestWhichDeviceIsAKey(t *testing.T) {
	for name, c := range map[string]struct {
		about []byte
		is    bool
	}{
		"a key":      {[]byte{0x06, 0xd0, 0xf1, 0x09, 0x01, 0xa1, 0x01, 0x09, 0x20}, true},
		"a keyboard": {[]byte{0x05, 0x01, 0x09, 0x06, 0xa1, 0x01, 0x05, 0x07}, false},
		"a long one": {[]byte{0xfe, 2, 0, 1, 1, 0x06, 0xd0, 0xf1}, true},
		"cut":        {[]byte{0x06, 0xd0}, false},
		"nothing":    {nil, false},
	} {
		if isKey(c.about) != c.is {
			t.Errorf("%s: %v", name, !c.is)
		}
	}
}

func TestNoKeyIsPluggedIn(t *testing.T) {
	was, wasDev := hidraw, dev
	defer func() { hidraw, dev = was, wasDev }()
	hidraw, dev = t.TempDir(), t.TempDir()
	ctx, end := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer end()
	if _, err := Make(ctx, Request{}); !errors.Is(err, ErrNone) {
		t.Errorf("without one: %v", err)
	}
	if os.Getuid() == 0 {
		t.Skip("everything is root's to open")
	}
	if err := os.MkdirAll(filepath.Join(hidraw, "hidraw3", "device"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidraw, "hidraw3", "device", "report_descriptor"), []byte{0x06, 0xd0, 0xf1, 0x09, 0x01}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dev, "hidraw3"), nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := Sign(t.Context(), Request{}); !errors.Is(err, ErrShut) {
		t.Errorf("one that is somebody else's: %v", err)
	}
}
