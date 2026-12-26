package fido

import (
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Supported says that SnmpLens uses the security keys of this computer.
func Supported() bool { return true }

// The keys are the raw HID devices whose description says so, which the system lets whoever
// is at the computer open (systemd's rules, uaccess).
var hidraw, dev = "/sys/class/hidraw", "/dev"

// Make has a key make one more of what it signs with, and waits for one to be plugged in and
// touched.
func Make(ctx context.Context, r Request) (Answer, error) {
	return whichever(ctx, func(c *channel, ctx context.Context) (Answer, error) { return c.make(ctx, r) })
}

// Sign has a key that was made sign.
func Sign(ctx context.Context, r Request) (Answer, error) {
	return whichever(ctx, func(c *channel, ctx context.Context) (Answer, error) { return c.sign(ctx, r) })
}

func whichever(ctx context.Context, do func(*channel, context.Context) (Answer, error)) (Answer, error) {
	for {
		keys, err := plugged()
		if len(keys) > 0 {
			a, err := anyOf(ctx, keys, do)
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				err = ErrNotTouched
			}
			return a, err
		}
		if err != nil {
			return Answer{}, err
		}
		if err := pause(ctx, 400*time.Millisecond); errors.Is(err, context.DeadlineExceeded) {
			return Answer{}, ErrNone
		} else if err != nil {
			return Answer{}, err
		}
	}
}

// plugged are the keys there are, open: an error is what is wrong with one when there is no
// other.
func plugged() (keys []port, err error) {
	list, _ := os.ReadDir(hidraw) // none where there is no such thing
	for _, d := range list {
		about, no := os.ReadFile(filepath.Join(hidraw, d.Name(), "device", "report_descriptor"))
		if no != nil || !isKey(about) {
			continue
		}
		f, no := os.OpenFile(filepath.Join(dev, d.Name()), os.O_RDWR, 0)
		switch {
		case no == nil:
			keys = append(keys, f)
		case errors.Is(no, fs.ErrPermission):
			err = ErrShut
		case !errors.Is(no, fs.ErrNotExist): // it is being unplugged
			err = no
		}
	}
	return keys, err
}

// isKey reads what a HID device says it is for: its first usage page is FIDO's.
func isKey(description []byte) bool {
	for len(description) > 0 {
		head := description[0]
		description = description[1:]
		if head == 0xfe { // a long item, which has its own length
			if len(description) < 2 || len(description) < 2+int(description[0]) {
				return false
			}
			description = description[2+int(description[0]):]
			continue
		}
		size := int(head & 3)
		if size == 3 {
			size = 4
		}
		if len(description) < size {
			return false
		}
		if head&0xfc == 0x04 {
			var page [4]byte
			copy(page[:], description[:size])
			return binary.LittleEndian.Uint32(page[:]) == 0xf1d0
		}
		description = description[size:]
	}
	return false
}
