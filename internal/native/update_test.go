package native

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/updater"
)

// fakeUpdates is what looks for an update and installs it.
type fakeUpdates struct {
	mu sync.Mutex
	// release is what a check finds, of the server a window cannot talk to when other is
	// set, and inFile what a file has; asked is what was asked, in order.
	release, other, inFile updater.UpdateInfo
	inFileErr              error
	asked                  []string
	// applied counts the installs asked, applyErr is what they answer, by what is there to
	// be installed by hand.
	applied  int
	applyErr error
	by       updater.ByHand
	packages team.Update
}

func (f *fakeUpdates) say(format string, args ...any) {
	f.asked = append(f.asked, fmt.Sprintf(format, args...))
}

func (f *fakeUpdates) FindUpdate(online bool) updater.UpdateInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.say("find online=%v", online)
	return f.release
}

func (f *fakeUpdates) FindUpdateOf(v *team.VersionError, online bool) updater.UpdateInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.say("find of %s online=%v", v.Server, online)
	return f.other
}

func (f *fakeUpdates) LetGo(v *team.VersionError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.say("let go of %s", v.Server)
}

func (f *fakeUpdates) FindUpdateIn(path string) (updater.UpdateInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.say("find in %s", path)
	return f.inFile, f.inFileErr
}

func (f *fakeUpdates) InstallUpdate(updater.UpdateInfo) (updater.ByHand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied++
	return f.by, f.applyErr
}

func (f *fakeUpdates) ServerPackages(context.Context) (team.Update, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.packages, nil
}

// finds sets what the next checks find.
func (f *fakeUpdates) finds(set func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	set()
}

// looked gives what was asked since the last time.
func (f *fakeUpdates) looked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.asked
	f.asked = nil
	return out
}

// The banner says a release as the webview's does, installs it, and goes
// away when told Later; a check that failed shows nothing.
func TestTheBannerAnnouncesARelease(t *testing.T) {
	s := newShell(t, 1400)
	if s.u.upd.shown {
		t.Fatal("a banner before any check")
	}
	s.app.finds(func() {
		s.app.release = updater.UpdateInfo{Available: true, CurrentVersion: "v1.11.0", LatestVersion: "v1.12.0", ReleaseNotes: "## What's new", CanSelfApply: true}
	})
	s.u.checkForUpdate()
	s.settle("the check", func() bool { return s.u.upd.shown })

	// The notes open read, as GitHub shows them, and not as written.
	s.push(&s.u.upd.toggle)
	s.frame()
	if !s.u.upd.notes || len(s.u.upd.noteBlocks) != 1 || s.u.upd.noteBlocks[0].kind != noteHeading || noteText(s.u.upd.noteBlocks[0]) != "## What's new" {
		t.Errorf("the notes opened %v as %+v", s.u.upd.notes, s.u.upd.noteBlocks)
	}

	// The download's progress, as the updater emits it.
	s.app.finds(func() { s.app.applyErr = errors.New("the signature does not verify") })
	s.push(&s.u.upd.install)
	s.u.m.onEvent("update:progress", 40)
	s.frame()
	s.settle("the install", func() bool { return !s.u.upd.downloading })
	if s.u.upd.failed != "the signature does not verify." || !s.u.upd.shown || s.app.applied != 1 {
		t.Errorf("a failed install: %q, shown %v, applied %d", s.u.upd.failed, s.u.upd.shown, s.app.applied)
	}
	s.push(&s.u.upd.later)
	if s.u.upd.shown {
		t.Error("Later kept the banner")
	}

	s.app.finds(func() { s.app.release = updater.UpdateInfo{Error: "GitHub could not be reached"} })
	s.u.checkForUpdate()
	s.settle("the second check", func() bool { return s.u.upd.failed != "" })
	if s.u.upd.shown {
		t.Error("a failed check showed the banner")
	}
}

// A window of a team is told that its server was updated, once, whatever it puts away, and
// what it is given to install by hand is said with the command.
func TestAServerGivesItsWindowItsUpdate(t *testing.T) {
	s := newMember(t, 1400, accounts.Reader)
	b := &s.u.upd
	at := func(version string, how ...func(*app.TeamState)) {
		s.app.isAt(atServer(accounts.Reader, func(st *app.TeamState) {
			st.Version = version
			for _, f := range how {
				f(st)
			}
		}))
	}
	s.app.finds(func() { s.app.general.AutoCheckUpdates = false })
	at("v1.17.0")
	s.frame()
	s.settle("the first look", func() bool { return b.find != nil && !b.looking })
	if b.shown {
		t.Error("a banner with nothing new")
	}
	s.app.finds(func() {
		s.app.release = updater.UpdateInfo{Available: true, From: updater.FromServer, CurrentVersion: "1.17.0", LatestVersion: "1.18.0"}
		s.app.by = updater.ByHand{Path: "/home/ana/Downloads/SnmpLens-v1.18.0-linux-amd64.deb", Command: "sudo apt install /home/ana/Downloads/SnmpLens-v1.18.0-linux-amd64.deb"}
	})
	at("v1.18.0")
	s.frame()
	s.settle("the update", func() bool { return b.shown })
	s.frame()
	s.wants("Your server runs SnmpLens 1.18.0", "Current version: 1.17.0", "Download")
	// Nobody said that GitHub may be asked, and a server is asked once a version.
	at("v1.18.0", lostWith(team.Away))
	s.frame()
	at("v1.18.0")
	s.frame()
	if got := s.app.looked(); !slices.Equal(got, []string{"find online=false", "find online=false"}) {
		t.Errorf("looked %q", got)
	}

	s.push(&b.install)
	s.settle("the package", func() bool { return b.byHand.Path != "" })
	s.frame()
	s.wants("The package is in /home/ana/Downloads/SnmpLens-v1.18.0-linux-amd64.deb", "sudo apt install", "Close")
	if b.updateable() {
		t.Error("it can be downloaded again")
	}
	s.push(&b.later)
	b.asked = ""
	s.frame()
	s.settle("the look after it was put away", func() bool { return b.asked != "" && !b.looking })
	if b.shown {
		t.Error("what was put away came back")
	}

	// Nothing for this computer: who can see to it is told how, the others whom to ask.
	b.away = ""
	b.checked(updater.UpdateInfo{Available: true, NoPackage: true, From: updater.FromServer, LatestVersion: "1.18.0"})
	s.frame()
	s.wants("This server has no package for this computer. Somebody who administers it")
	s.app.looked()
	s.push(&b.again)
	s.settle("another look", func() bool { return !b.looking })
	if got := s.app.looked(); !slices.Equal(got, []string{"find online=true"}) {
		t.Errorf("looked again %q", got)
	}
	s.app.isAt(atServer(accounts.Admin, func(st *app.TeamState) { st.Version = "v1.18.0" }))
	b.checked(updater.UpdateInfo{Available: true, NoPackage: true, From: updater.FromServer, LatestVersion: "1.18.0"})
	s.frame()
	s.wants("Run this command on the server", "sudo snmplens server update")

	// What comes after the server's is for the server first.
	b.checked(updater.UpdateInfo{Available: true, ServerFirst: true, LatestVersion: "1.19.0"})
	s.frame()
	s.wants("SnmpLens 1.19.0 is available", "Your server comes first", "sudo snmplens server update")
	if b.updateable() {
		t.Error("a window may go past its server")
	}
}

// The file of a release is opened where there is no network.
func TestAnUpdateFromAFile(t *testing.T) {
	s := newShell(t, 1400)
	s.u.files = &fakeDialogs{picked: []string{"/media/key/SnmpLens-offline.tar.gz"}}
	s.u.m.mu.Lock()
	s.u.m.started = true
	s.u.m.mu.Unlock()
	s.size.Y = 2400
	s.u.openSection("general")
	s.frame()
	g, b := &s.u.settings.general, &s.u.upd
	said := func(what string) {
		t.Helper()
		n := len(s.said)
		s.push(&g.fromFile)
		s.settle(what, func() bool {
			return !g.opening && slices.ContainsFunc(s.said[n:], func(said string) bool { return strings.Contains(said, what) })
		})
	}
	s.app.finds(func() { s.app.inFileErr = fmt.Errorf("%w: /media/key/x", updater.ErrNotBundle) })
	said("This is not the file of a release. The one to choose is called SnmpLens-offline.tar.gz.")
	s.app.finds(func() {
		s.app.inFileErr = nil
		s.app.inFile = updater.UpdateInfo{From: updater.FromFile, CurrentVersion: "1.17.0", LatestVersion: "1.16.0"}
	})
	said("This file is SnmpLens 1.16.0, and this window is 1.17.0")
	if b.shown {
		t.Error("an older release was offered")
	}
	b.away = "1.18.0"
	s.app.finds(func() {
		s.app.inFile = updater.UpdateInfo{Available: true, From: updater.FromFile, CanSelfApply: true, CurrentVersion: "1.17.0", LatestVersion: "1.18.0"}
	})
	said("SnmpLens 1.18.0 is available")
	if !b.shown || !b.updateable() {
		t.Error("the release of the file is not offered")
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
