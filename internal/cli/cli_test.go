package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"SnmpLens/internal/windowpref"
	"SnmpLens/pkg/dirlock"
	"SnmpLens/pkg/updater"
)

// The copy an update relaunches is told which process to wait for; anything
// else on that line must not make it wait for a process it was not given.
func TestAfterUpdateNamesTheProcessToWaitFor(t *testing.T) {
	for _, tc := range []struct {
		args []string
		pid  int
		ok   bool
	}{
		{[]string{updater.AfterUpdateFlag, "4242"}, 4242, true},
		{[]string{updater.AfterUpdateFlag}, 0, false},
		{[]string{updater.AfterUpdateFlag, "x"}, 0, false},
		{[]string{updater.AfterUpdateFlag, "-1"}, 0, false},
		{[]string{updater.AfterUpdateFlag, "0"}, 0, false},
		{nil, 0, false},
	} {
		pid, ok := afterUpdatePID(tc.args)
		if ok != tc.ok || (ok && pid != tc.pid) {
			t.Errorf("afterUpdatePID(%q) = %d, %v; want %d, %v", tc.args, pid, ok, tc.pid, tc.ok)
		}
	}
}

// awayFromTheDesktop points the window's lock at a directory of the test's,
// so that a test never waits for, nor writes beside, the window of whoever
// runs it.
func awayFromTheDesktop(t *testing.T) string {
	dir := t.TempDir()
	was := windowDir
	windowDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { windowDir = was })
	return dir
}

// The relaunched copy is the desktop application: Run waits for the copy that
// started it, then hands over.
func TestAfterUpdateStartsTheDesktopApplication(t *testing.T) {
	awayFromTheDesktop(t)
	gone := exec.Command(os.Args[0], "-test.run=^$")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if handled, _ := Run([]string{updater.AfterUpdateFlag, strconv.Itoa(gone.Process.Pid)}); handled {
		t.Fatal("--after-update was taken for a command; the window would never open")
	}
	if time.Since(start) > 5*time.Second {
		t.Error("waited for a copy that had already exited")
	}
}

// A copy started in another Flatpak sandbox cannot see the process that
// started it: it waits for that process's window to let go of its lock.
func TestACopyStartedAgainWaitsForTheWindowItReplaces(t *testing.T) {
	dir := awayFromTheDesktop(t)
	release, err := dirlock.LockFile(filepath.Join(dir, windowpref.LockName))
	if err != nil {
		t.Fatal(err)
	}
	let := time.AfterFunc(400*time.Millisecond, release)
	defer let.Stop()
	start := time.Now()
	if handled, _ := Run([]string{updater.AfterUpdateFlag}); handled {
		t.Fatal("--after-update was taken for a command")
	}
	if waited := time.Since(start); waited < 350*time.Millisecond || waited > 10*time.Second {
		t.Errorf("went on after %v; the window let go of its lock after 400ms", waited)
	}
}

func TestTheArgumentsNameTheWindowThisOnce(t *testing.T) {
	for _, arg := range []string{"ui", "webview"} {
		if handled, _ := Run([]string{arg}); handled {
			t.Fatalf("%s was handled as a command; it opens the desktop application", arg)
		}
	}
	for _, chosen := range []Desktop{Native, WebView} {
		if Window([]string{"ui"}, chosen) != Native {
			t.Error("ui does not open the native window")
		}
		if Window([]string{"webview"}, chosen) != WebView {
			t.Error("webview does not open the classic window")
		}
		for _, args := range [][]string{nil, {}, {updater.AfterUpdateFlag, "1"}} {
			if Window(args, chosen) != chosen {
				t.Errorf("%q does not open the window chosen", args)
			}
		}
	}
}
