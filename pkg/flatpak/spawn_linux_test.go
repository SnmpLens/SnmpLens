package flatpak

import (
	"bytes"
	"testing"

	"github.com/godbus/dbus/v5"
)

// The portal declares Spawn(ay cwd_path, aay argv, a{uh} fds, a{ss} envs, u
// flags, a{sv} options) and answers any other signature with an error, and it
// reads each byte string up to its NUL: one without reads as empty.
func TestTheSpawnCallIsWhatThePortalReads(t *testing.T) {
	args := spawnArgs("/home/a", []string{"/app/bin/snmplens", "--after-update"}, []int{1, 2})
	if sig := dbus.SignatureOf(args...).String(); sig != "ayaaya{uh}a{ss}ua{sv}" {
		t.Fatalf("signature %s", sig)
	}
	if cwd := args[0].([]byte); !bytes.Equal(cwd, []byte("/home/a\x00")) {
		t.Errorf("cwd %q", cwd)
	}
	argv := args[1].([][]byte)
	if len(argv) != 2 || !bytes.Equal(argv[0], []byte("/app/bin/snmplens\x00")) || !bytes.Equal(argv[1], []byte("--after-update\x00")) {
		t.Errorf("argv %q", argv)
	}
	fds := args[2].(map[uint32]dbus.UnixFD)
	if len(fds) != 2 || fds[1] != 1 || fds[2] != 2 {
		t.Errorf("fds %v: want this process's standard output and error, under their own numbers", fds)
	}
	if flags := args[4].(uint32); flags != 0 {
		t.Errorf("flags %d", flags)
	}
}

func TestOnlyOpenDescriptorsArePassed(t *testing.T) {
	if got := openOf(1, 2, 987654); len(got) != 2 {
		t.Errorf("%v", got)
	}
}
