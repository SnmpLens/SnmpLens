package windowpref

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"SnmpLens/pkg/dirlock"
)

func yes() bool { return true }
func no() bool  { return false }

func TestTheWindowThatWouldOpenIsTheOneOpened(t *testing.T) {
	asked := func() bool { t.Error("asked for nothing"); return false }
	base := Start{Chosen: Native, Carried: true, Reader: no, Ready: yes, Failed: no, Due: no, Kept: yes}
	for name, c := range map[string]struct {
		change func(*Start)
		want   Opening
	}{
		"a new installation":               {func(s *Start) { s.Ready, s.Failed, s.Kept = asked, asked, asked }, Opening{Window: Native}},
		"the classic one chosen":           {func(s *Start) { s.Chosen = WebView }, Opening{Window: WebView}},
		"chosen, and nothing draws it":     {func(s *Start) { s.Chosen, s.Ready = WebView, no }, Opening{Window: Native, Instead: Missing}},
		"chosen, and it did not open":      {func(s *Start) { s.Chosen, s.Failed = WebView, yes }, Opening{Window: Native, Instead: Failed}},
		"named, though it did not open":    {func(s *Start) { s.Named, s.Failed = WebView, yes }, Opening{Window: WebView}},
		"named, and nothing draws it":      {func(s *Start) { s.Named, s.Ready = WebView, no }, Opening{Window: Native, Instead: Missing}},
		"the native one named":             {func(s *Start) { s.Named, s.Chosen, s.Reader = Native, WebView, asked }, Opening{Window: Native}},
		"a screen reader":                  {func(s *Start) { s.Reader = yes }, Opening{Window: WebView, Reader: true}},
		"a screen reader without it":       {func(s *Start) { s.Reader, s.Ready, s.Failed = yes, no, yes }, Opening{Window: WebView, Reader: true}},
		"1.11 before it":                   {func(s *Start) { s.Due = yes }, Opening{Window: WebView, HandOver: true}},
		"1.11 before it, without it":       {func(s *Start) { s.Due, s.Ready = yes, no }, Opening{Window: Native, Instead: NotHandedOver}},
		"1.11 before it, not opening":      {func(s *Start) { s.Due, s.Failed = yes, yes }, Opening{Window: Native, Instead: NotHandedOver}},
		"only --headless before it":        {func(s *Start) { s.Due, s.Ready, s.Kept = yes, no, no }, Opening{Window: Native}},
		"the same, not opening":            {func(s *Start) { s.Due, s.Failed, s.Kept = yes, yes, no }, Opening{Window: Native}},
		"a build with the native one only": {func(s *Start) { s.Carried, s.Named, s.Ready = false, WebView, asked }, Opening{Window: Native}},
	} {
		s := base
		c.change(&s)
		if got := Decide(s); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
	if got := (Opening{Window: WebView}).Refused(); got != (Opening{Window: Native, Instead: Missing}) {
		t.Errorf("refused: %+v", got)
	}
	if got := (Opening{Window: WebView, HandOver: true}).Refused(); got != (Opening{Window: Native, Instead: NotHandedOver}) {
		t.Errorf("a hand-over refused: %+v", got)
	}
}

// opensAndDies is run in a process of its own: a window that ends while it
// opens leaves its mark, and gives up its lock by dying.
const opensAndDies = "SNMPLENS_TEST_OPENS_IN"

func TestMain(m *testing.M) {
	if dir := os.Getenv(opensAndDies); dir != "" {
		Open(dir)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestAWindowThatDiedOpeningIsKnown(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "SnmpLens")
	if DidNotOpen(dir) {
		t.Fatal("never opened, and said not to open")
	}
	opened := Open(dir)
	if DidNotOpen(dir) {
		t.Error("still opening, and said not to have opened")
	}
	// A second launch meanwhile, which the first window answers.
	Open(dir)()
	if DidNotOpen(dir) {
		t.Error("a second launch undid the first one's mark or lock")
	}
	opened()
	opened()
	if DidNotOpen(dir) {
		t.Error("opened, and said not to have")
	}
	// A second launch once it is open is sent to it, and draws nothing.
	release, err := dirlock.LockFile(filepath.Join(dir, LockName))
	if err != nil {
		t.Fatal(err)
	}
	Open(dir)
	if DidNotOpen(dir) {
		t.Error("a launch sent to the open window is taken for one that did not open")
	}
	release()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), opensAndDies+"="+dir)
	if err := cmd.Run(); err == nil {
		t.Fatal("the process that was to die did not")
	}
	if !DidNotOpen(dir) {
		t.Fatal("a window that died while it opened is not known")
	}
	if !DidNotOpen(dir) {
		t.Error("asking once was enough to forget it")
	}
	if err := TryAgain(dir); err != nil || DidNotOpen(dir) {
		t.Errorf("tried again: %v, still said not to have opened: %v", err, DidNotOpen(dir))
	}
	if err := TryAgain(dir); err != nil {
		t.Error(err)
	}
}

func TestAHandOverIsOwedUntilItIsSettled(t *testing.T) {
	dir := t.TempDir()
	if err := Owe(dir); err != nil {
		t.Fatal(err)
	}
	if c := Load(dir); !c.Owed || c.Window != Native {
		t.Fatalf("%+v", c)
	}
	c := Load(dir)
	c.Welcomed = true
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	if err := Settle(dir); err != nil {
		t.Fatal(err)
	}
	if c := Load(dir); c.Owed || !c.Welcomed {
		t.Errorf("settled: %+v", c)
	}
}
