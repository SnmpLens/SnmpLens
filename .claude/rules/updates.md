---
paths:
  - "pkg/updater/**"
  - "internal/server/{updates,backup}*.go"
  - "internal/server/testdata/frozen.txt"
  - "internal/app/updates*.go"
  - "internal/cli/serverupdate*.go"
  - "internal/sysvc/{program,server}_linux*.go"
  - "internal/native/{update,serversettings,door}*.go"
  - "pkg/database/migrate*.go"
  - "tools/updatersign/**"
  - "build/docker/**"
  - ".github/workflows/release.yml"
  - "docs/update.html"
  - "design/updates.md"
---

# Updating, with or without the Internet

**The server first, then it updates the windows** (`design/updates.md`). A team's version is its server's: a window goes to
it and is never offered a later one. Nothing is installed by itself, and the server never looks for a version.

**One file has a whole release** (`updater.BundleFile`, `SnmpLens-offline.tar.gz`): the signed list first, then the notes,
the packages of every system, the server's archives, its images and `compose.yaml`. `tools/updatersign bundle` writes it with
the code that reads it. It adds nothing to trust: the list is the one every copy checks with the key it has, and a file is
written under a name of the list, whole and with its sum, or not at all (`WriteWhole`). What a release adds is added to
`release.yml`, to `internal/app/release_test.go` and, when it is not for a window, to `ForWindows`.

**A `Source` is where a release is read from**: GitHub, the file, or the server of a team (`serverSource` in
`internal/app/updates.go`). The rest of the updater does not know which. `Service.Take` installs what was shown and nothing
that a later look found meanwhile. What takes somebody's rights is fetched, checked, and given with its command (`ByHand`).

**Two calls never change**: `UpdateOffer` and `UpdatePart`, for a window whose `team.Number` is another once its person has
proved who they are (`internal/server/testdata/frozen.txt`: the bytes a window of the first version says, answered by today's
server, never rewritten). Without them, a change of number leaves every window to be updated by hand.

**`snmplens server update`** (`internal/cli/serverupdate.go`) changes nothing before the whole file is known to be ours.
Its own package is written where root alone reaches it (`sysvc.UpdateDir`), never by way of the server's directory. The
program is replaced the way it came (`sysvc.PutProgram`): by its package manager, or as a file. The new one is started
by its own `server install`, which waits until it answers; otherwise the one before is put back with its database. In a
container the program is the image's, and the command keeps the windows' packages alone.

**The tables**: the new server keeps `before-update.db` before its first step, whoever installed it. A step that the version
before cannot live with says so (`Step.Breaks`), and then alone does going back cost what was done since. On PostgreSQL that
is left to a person (`ErrByHand`): SnmpLens empties no database that may hold what is not its own. A step whose `Breaks` is
forgotten is a server put back on tables it cannot read.

**One service, one image.** The server's holds the server alone. PostgreSQL is another, from its own image, and so will be
whatever is added beside: nothing is put in the server's.

**A program that replaced itself is started by the name it had before** (`applyBinary`): on Linux `os.Executable` then names
the file that was renamed and deleted, so the portable program closed and never came back, up to v1.16.0. Only the real
program replaced by the real one shows such a thing, and `TestAProgramReplacedStartsAgain` does that on each system.

**Trying it** takes a server with systemd, root and two releases signed by a test key: a container of its own, never this
computer. What to go through: a good version, one that does not start, one whose step breaks, back from each, by file, by
`.deb`, and over PostgreSQL. `tools/composecheck.sh` does the container's part in CI.
