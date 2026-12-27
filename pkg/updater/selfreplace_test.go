package updater

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// replacesItself names, in a copy of this test, the file it replaces itself with: whoever is
// started then says so beside it.
const replacesItself = "SNMPLENS_TEST_REPLACES_ITSELF"

func TestMain(m *testing.M) {
	with := os.Getenv(replacesItself)
	if with == "" {
		os.Exit(m.Run())
	}
	if len(os.Args) == 3 && os.Args[1] == AfterUpdateFlag {
		pid, _ := strconv.Atoi(os.Args[2])
		exe, _ := os.Executable()
		said := fmt.Sprintf("%v %s", WaitForExit(pid, 20*time.Second), filepath.Base(exe))
		if err := os.WriteFile(with+".said", []byte(said), 0o600); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	quit := false
	s := &Service{quit: func() { quit = true }}
	if err := s.applyBinary(with); err != nil || !quit {
		fmt.Println(err, quit)
		os.Exit(1)
	}
	os.Exit(0)
}

// A program that replaces itself is running again afterwards, by the name it had, once the
// one before has ended: on Linux it was started by the name of a file that was gone.
func TestAProgramReplacedStartsAgain(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	name := "SnmpLens" + filepath.Ext(exe)
	program, with := filepath.Join(dir, name), filepath.Join(dir, "downloaded")
	for _, to := range []string{program, with} {
		copyProgram(t, exe, to)
	}
	was := fileAt(t, program)
	run := exec.Command(program)
	run.Env = append(os.Environ(), replacesItself+"="+with)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var said []byte
	for until := time.Now().Add(30 * time.Second); time.Now().Before(until) && len(said) == 0; time.Sleep(50 * time.Millisecond) {
		said, _ = os.ReadFile(with + ".said")
	}
	if want := "true " + name; string(said) != want {
		t.Errorf("the copy after it says %q, not %q", said, want)
	}
	if os.SameFile(was, fileAt(t, program)) {
		t.Error("it was not replaced")
	}
	// Windows deletes no program that runs, and this one is ending.
	for until := time.Now().Add(10 * time.Second); os.RemoveAll(dir) != nil && time.Now().Before(until); {
		time.Sleep(50 * time.Millisecond)
	}
}

// fileAt is which file has a name now. It is asked of the file once open: on Windows, what
// os.Stat gives looks for the file by its name only when it is compared, once replaced.
func fileAt(t *testing.T, path string) os.FileInfo {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	is, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	return is
}

func copyProgram(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
}
