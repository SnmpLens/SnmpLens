package cli

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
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
	if handled, _ := Run([]string{updater.AfterUpdateFlag, strconv.Itoa(gone.Process.Pid)}, app.Options{}); handled {
		t.Fatal("--after-update was taken for a command; the window would never open")
	}
	if time.Since(start) > 20*time.Second {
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
	if handled, _ := Run([]string{updater.AfterUpdateFlag}, app.Options{}); handled {
		t.Fatal("--after-update was taken for a command")
	}
	if waited := time.Since(start); waited < 350*time.Millisecond || waited > 20*time.Second {
		t.Errorf("went on after %v; the window let go of its lock after 400ms", waited)
	}
}

func TestTheArgumentsNameTheWindowThisOnce(t *testing.T) {
	for _, arg := range []string{"ui", "webview"} {
		if handled, _ := Run([]string{arg}, app.Options{}); handled {
			t.Fatalf("%s was handled as a command; it opens the desktop application", arg)
		}
	}
	if Window([]string{"ui"}) != windowpref.Native {
		t.Error("ui does not open the native window")
	}
	if Window([]string{"webview"}) != windowpref.WebView {
		t.Error("webview does not open the classic window")
	}
	for _, args := range [][]string{nil, {}, {updater.AfterUpdateFlag, "1"}} {
		if w := Window(args); w != "" {
			t.Errorf("%q names the window %q, and the settings would not be asked", args, w)
		}
	}
}

// Standard output is the protocol's alone: what the server answers is JSON,
// one message a line, and what anything else prints goes to stderr. An agent
// allowed nothing still connects, and is told why nothing answers.
func TestTheAgentsServerSpeaksOnStandardOutputOnly(t *testing.T) {
	in, client, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	read, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, logs := os.Stdout, log.Writer()
	os.Stdout = out
	defer func() { os.Stdout = stdout; log.SetOutput(logs) }()

	done := make(chan int, 1)
	go func() {
		done <- mcpCommand([]string{"--data-dir", t.TempDir()}, app.Options{}, in, io.Discard)
		out.Close()
	}()
	answers := bufio.NewScanner(read)
	ask := func(line, want string) {
		t.Helper()
		if _, err := io.WriteString(client, line+"\n"); err != nil {
			t.Fatal(err)
		}
		if want == "" {
			return
		}
		if !answers.Scan() {
			t.Fatalf("no answer to %s", line)
		}
		if !json.Valid(answers.Bytes()) || !strings.Contains(answers.Text(), want) {
			t.Fatalf("answered %s, want %q in it", answers.Text(), want)
		}
	}
	ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, `"snmplens"`)
	ask(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, "")
	ask(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"targets","arguments":{}}}`, "switched off")
	client.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("it ended with %d when its input ended", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("it did not end with its input")
	}
	if answers.Scan() {
		t.Errorf("something else was written: %s", answers.Text())
	}
}
