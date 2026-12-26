package program

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The tests run this very binary as the program, so that they are the same on
// every platform: what it does is asked through its environment.
const role = "PROGRAM_TEST_ROLE"

func TestMain(m *testing.M) {
	switch os.Getenv(role) {
	case "":
		os.Exit(m.Run())
	case "echo":
		in, _ := io.ReadAll(os.Stdin)
		dir, _ := os.Getwd()
		fmt.Printf("args %q\nstdin %s\nsource %s\ndir %s\n", os.Args[1:], in, os.Getenv("SNMPLENS_SOURCE"), dir)
		fmt.Println("stale", os.Getenv("SNMPLENS_STALE") != "")
	case "deaf": // ends without reading a word of what it is given
	case "fail":
		fmt.Println("looking")
		fmt.Fprintln(os.Stderr, "\x1b[31mis empty: no such ticket\x1b[0m")
		os.Exit(3)
	case "loud":
		for i := range 5000 {
			fmt.Println("line", i)
		}
	case "parent":
		// A child that would outlive it, and say so in a file.
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), role+"=child")
		child.Stdout = os.Stdout
		child.Start()
		time.Sleep(20 * time.Second)
	case "child":
		time.Sleep(1500 * time.Millisecond)
		os.WriteFile(os.Getenv("LEFT"), nil, 0o600)
	case "leaves":
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), role+"=sleeper")
		child.Stdout = os.Stdout
		child.Start()
		fmt.Println("done")
	case "sleeper":
		time.Sleep(8 * time.Second)
	}
	os.Exit(0)
}

func self(t *testing.T, as string, env ...string) Command {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Command{Path: exe, Env: append(env, role+"="+as), Timeout: 30 * time.Second}
}

func TestAProgramIsGivenWhatItIsAsked(t *testing.T) {
	t.Setenv("SNMPLENS_STALE", "from whoever started SnmpLens")
	c := self(t, "echo", Var("SOURCE", "10.0.0.1"))
	c.Args = []string{"--team", `two words; "$HOME" %PATH% *`}
	c.Stdin = []byte(`{"a":1}`)
	res, err := Run(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		fmt.Sprintf("args %q", c.Args), `stdin {"a":1}`, "source 10.0.0.1",
		"dir ", filepath.Base(filepath.Dir(c.Path)), "stale false",
	} {
		if !strings.Contains(res.Output, want) {
			t.Errorf("no %q in:\n%s", want, res.Output)
		}
	}
}

func TestAProgramMayIgnoreWhatItIsGiven(t *testing.T) {
	c := self(t, "deaf")
	c.Stdin = make([]byte, 1<<20) // more than a pipe holds
	if res, err := Run(c); err != nil || res.Output != "" {
		t.Errorf("%q, %v", res.Output, err)
	}
}

// What a program prints is not read for whether to try again: "is empty" is one
// of the texts pkg/notify gives a delivery up on.
func TestAProgramThatFailsSaysWhy(t *testing.T) {
	res, err := Run(self(t, "fail"))
	var exited *Exited
	if !errors.As(err, &exited) || exited.Code != 3 || exited.Permanent() {
		t.Fatalf("%v", err)
	}
	if got := err.Error(); got != "the program ended with code 3: is empty: no such ticket" {
		t.Errorf("%q", got)
	}
	if res.Output != "looking\nis empty: no such ticket" {
		t.Errorf("printed %q", res.Output)
	}
}

func TestTheEndOfALongOutputIsKept(t *testing.T) {
	res, err := Run(self(t, "loud"))
	if err != nil || !strings.HasSuffix(res.Output, "line 4999") || !strings.HasPrefix(res.Output, "…") ||
		len(res.Output) > maxOutput+len("…") {
		t.Errorf("%v, %d bytes ending in %q", err, len(res.Output), lastLine(res.Output))
	}
}

func TestAProgramTooLongIsStoppedWithWhatItStarted(t *testing.T) {
	left := filepath.Join(t.TempDir(), "left")
	c := self(t, "parent", "LEFT="+left)
	c.Timeout = 700 * time.Millisecond
	began := time.Now()
	_, err := Run(c)
	var late *TooLong
	if !errors.As(err, &late) || !late.Timeout() || late.Permanent() {
		t.Fatalf("%v", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("stopped after %s", took)
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(left); err == nil {
		t.Error("the program it had started went on")
	}
}

// A script that puts something in the background ends well all the same.
func TestWhatAProgramLeavesRunningIsNotAFailure(t *testing.T) {
	began := time.Now()
	res, err := Run(self(t, "leaves"))
	if err != nil || res.Output != "done" {
		t.Errorf("%q, %v", res.Output, err)
	}
	if took := time.Since(began); took > 7*time.Second {
		t.Errorf("waited %s for it", took)
	}
}

func TestWhatCannotBeRunIsSaidBefore(t *testing.T) {
	dir := t.TempDir()
	text := filepath.Join(dir, "notes.txt")
	os.WriteFile(text, []byte("hello"), 0o600)
	for _, path := range []string{"", "notify.sh", filepath.Join("bin", "notify.exe"), dir, text, filepath.Join(dir, "gone.exe")} {
		_, err := Run(Command{Path: path, Timeout: time.Second})
		var never *Cannot
		if !errors.As(err, &never) || !never.Permanent() {
			t.Errorf("%q: %v", path, err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	// Marked as a program, and nothing the system can run.
	odd := filepath.Join(dir, "odd")
	os.WriteFile(odd, []byte("no line says what reads this"), 0o700)
	lost := filepath.Join(dir, "lost")
	os.WriteFile(lost, []byte("#!/nowhere/python9\n"), 0o700)
	// As an editor of Windows leaves a script that is right.
	typed := filepath.Join(dir, "typed")
	os.WriteFile(typed, []byte("#!/bin/sh\r\necho hello\r\n"), 0o700)
	for path, says := range map[string]string{odd: "", lost: "/nowhere/python9, which its first line names", typed: "end as Windows ends them"} {
		_, err := Run(Command{Path: path, Timeout: time.Second})
		var never *Cannot
		if !errors.As(err, &never) || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", path, err)
		}
	}
}

// A .bat reads %SNMPLENS_SUMMARY% as if it had been typed there.
func TestWhatTheNetworkSentEndsNoLine(t *testing.T) {
	const sent = "up\r\nSNMPLENS_X=1\x00\x1b[2J \" & echo more | %PATH% \u2028end"
	for goos, want := range map[string]string{
		"linux":   "up  SNMPLENS_X=1  [2J \" & echo more | %PATH%  end",
		"windows": "up  SNMPLENS_X=1  [2J     echo more    PATH   end",
	} {
		if got := clean(goos, sent); got != want {
			t.Errorf("%s: %q, not %q", goos, got, want)
		}
	}
	if long := clean("linux", strings.Repeat("é", 5000)); len(long) != maxValue || strings.Trim(long, "é") != "" {
		t.Errorf("%d bytes, cut inside a character", len(long))
	}
}

// The same, through a script as people write them.
func TestAScriptReadsItsVariables(t *testing.T) {
	name, script := "say.sh", "#!/bin/sh\necho $SNMPLENS_SUMMARY\n"
	if runtime.GOOS == "windows" {
		name, script = "say.bat", "@echo off\r\necho %SNMPLENS_SUMMARY%\r\n"
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Command{Path: path, Timeout: 30 * time.Second,
		Env: []string{Var("SUMMARY", "link down & echo second > written.txt\nthird")}})
	if err != nil || strings.Contains(res.Output, "\n") || !strings.HasPrefix(res.Output, "link down") {
		t.Errorf("%q, %v", res.Output, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "written.txt")); err == nil {
		t.Error("what the trap carried was read as a command")
	}
}

func TestTheEnvironmentIsOnesOwnAndTheEvents(t *testing.T) {
	got := environment([]string{"PATH=/bin", "SNMPLENS_ID=old", "snmplens_kind=old"}, []string{"SNMPLENS_ID=1"})
	if !slices.Equal(got, []string{"PATH=/bin", "SNMPLENS_ID=1"}) {
		t.Errorf("%q", got)
	}
}
