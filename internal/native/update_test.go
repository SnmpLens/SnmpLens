package native

import (
	"errors"
	"os"
	"regexp"
	"testing"

	"SnmpLens/pkg/updater"
)

// The banner says a release as the webview's does, installs it, and goes
// away when told Later; a check that failed shows nothing.
func TestTheBannerAnnouncesARelease(t *testing.T) {
	s := newShell(t, 1400)
	if s.u.upd.shown {
		t.Fatal("a banner before any check")
	}
	s.app.mu.Lock()
	s.app.release = updater.UpdateInfo{Available: true, CurrentVersion: "v1.11.0", LatestVersion: "v1.12.0", ReleaseNotes: "## What's new", CanSelfApply: true}
	s.app.mu.Unlock()
	s.u.checkForUpdate()
	s.settle("the check", func() bool { return s.u.upd.shown })

	// The notes open read, as GitHub shows them, and not as written.
	s.push(&s.u.upd.toggle)
	s.frame()
	if !s.u.upd.notes || len(s.u.upd.noteBlocks) != 1 || s.u.upd.noteBlocks[0].kind != noteHeading || noteText(s.u.upd.noteBlocks[0]) != "## What's new" {
		t.Errorf("the notes opened %v as %+v", s.u.upd.notes, s.u.upd.noteBlocks)
	}

	// The download's progress, as the updater emits it.
	s.app.mu.Lock()
	s.app.applyErr = errors.New("the signature does not verify")
	s.app.mu.Unlock()
	s.push(&s.u.upd.install)
	s.u.m.onEvent("update:progress", 40)
	s.frame()
	s.settle("the install", func() bool { return !s.u.upd.downloading })
	if s.u.upd.failed != "the signature does not verify" || !s.u.upd.shown || s.app.applied != 1 {
		t.Errorf("a failed install: %q, shown %v, applied %d", s.u.upd.failed, s.u.upd.shown, s.app.applied)
	}
	s.push(&s.u.upd.later)
	if s.u.upd.shown {
		t.Error("Later kept the banner")
	}

	s.app.mu.Lock()
	s.app.release = updater.UpdateInfo{Error: "GitHub could not be reached"}
	s.app.mu.Unlock()
	s.u.checkForUpdate()
	s.settle("the second check", func() bool { return s.u.upd.failed != "" })
	if s.u.upd.shown {
		t.Error("a failed check showed the banner")
	}
}

// A copy a package manager owns is told what updates it, as
// utils/updateManager.js tells it, and offered nothing to install.
func TestAManagedCopyIsToldWhatUpdatesIt(t *testing.T) {
	for _, c := range []struct {
		info    updater.UpdateInfo
		key     string
		command string
	}{
		{updater.UpdateInfo{}, "", ""},
		{updater.UpdateInfo{Managed: true}, "update.managed.system", ""},
		{updater.UpdateInfo{Managed: true, Manager: "scoop", UpdateCommand: "scoop update snmplens"}, "update.managed.command", "scoop update snmplens"},
		{updater.UpdateInfo{Managed: true, Manager: "pacman", Package: "snmplens-bin"}, "update.managed.package", ""},
		{updater.UpdateInfo{Managed: true, Manager: "nixpkgs"}, "update.managed.named", ""},
	} {
		msg, command, ok := managedNotice(c.info)
		if ok != (c.key != "") || msg.key != c.key || command != c.command {
			t.Errorf("%+v: %v %q %v", c.info, msg, command, ok)
		}
	}
	if managerName("choco") != "Chocolatey" || managerName("nixpkgs") != "nixpkgs" {
		t.Error("the managers' names")
	}

	// The names are the renderer's.
	js, err := os.ReadFile("../../frontend/src/utils/updateManager.js")
	if err != nil {
		t.Fatal(err)
	}
	body := regexp.MustCompile(`(?s)export const managerNames = \{(.*?)\};`).FindSubmatch(js)
	if body == nil {
		t.Fatal("no managerNames in updateManager.js")
	}
	names := map[string]string{}
	for _, m := range regexp.MustCompile(`(\w+):\s*'([^']*)'`).FindAllSubmatch(body[1], -1) {
		names[string(m[1])] = string(m[2])
	}
	if len(names) != len(managerNames) {
		t.Errorf("the renderer names %v, this window %v", names, managerNames)
	}
	for id, name := range names {
		if managerNames[id] != name {
			t.Errorf("%s: %q here, %q in the renderer", id, managerNames[id], name)
		}
	}
}
