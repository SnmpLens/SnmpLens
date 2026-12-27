# Updating, with or without the Internet

SnmpLens updates itself from GitHub, one computer at a time. With a server for a team that leaves three things to be
settled: how the server is updated, how ten windows follow it, and how any of it is done where nothing reaches the
Internet, which is where such a tool is often used.

## The rule

**The server first, then it updates the windows.** The version of a team is that of its server: a window goes to it, and
never past it. Nothing is sent to anybody who does not ask, and a server never goes out by itself.

## One file

A release has one more file, `SnmpLens-offline.tar.gz`: the signed list of the release (`SnmpLens-checksums.txt` and its
`.sig`), then the packages of every system, the server for amd64 and arm64, its image for Docker and `compose.yaml`. It
is what is carried in on a USB key, and what a server downloads when it is told to.

- **It adds nothing to trust.** The list is the one every copy already checks, with the key it has in it. The list comes
  first in the file, so that it is checked before anything else is read, and each package is written under a name of the
  list, whole and with its sum, or not at all.
- `pkg/updater` writes it (`tools/updatersign bundle`, in `release.yml`) and reads it, so that the two cannot differ.
- The portable archives are left out: they hold the same program as a file that is there.

What reads a release is a `Source`: GitHub, a file, or the server of a team. The rest of the updater does not know which.

## The server

`snmplens server update FILE`, as root, on the computer that runs it as a service:

1. checks the file, and refuses a version older than the one there;
2. keeps the windows' packages, in the server's directory;
3. keeps the program there is, puts the new one in its place, and starts the server again;
4. waits until it answers, as that version. If it does not, the former program is put back and started, and what went
   wrong is said.

`--check` does the first step alone. Without a file it takes the latest release from GitHub: only when somebody runs it.
`-` is the standard input.

**The program is replaced the way it came.** A `.deb` or `.rpm` is installed by its package manager, which then knows
what is there; a program put there by hand is replaced by another file. A package of anybody else's (pacman) is left to
whoever made it, which is said.

**In a container the program is the image's.** `server update` keeps the windows' packages and nothing else. The image
is one file for `docker load`, and holds the server alone: PostgreSQL is a service of its own beside it, from its own
image, as whatever comes to be added will be.

### The database

A server brings its tables up to date as it starts, from any version, each step whole or not at all. Most steps add, and
the version before goes on working from what they leave (`Step.Breaks`).

**Before its tables change, the server keeps a copy of what they held** (`before-update.db`, in its directory), whoever
installed the new version: `server update`, `apt`, Docker. In PostgreSQL the readings are left out of it, unless a step
breaks something: there may be hundreds of millions, and a step that only adds loses none. The copy is as sealed as the
database is, takes the place of the one before, and goes after thirty days.

`server update --back` puts the former program back. The database stays as it is when that version can use it, and nothing is
lost. When it cannot, the command says so and changes nothing, and `--back --with-database` puts the copy back, with what
it costs: whatever was done since. On PostgreSQL the program is put back and the database is left to a person, who empties
it and runs `server restore before-update.db`: SnmpLens empties no database that may hold what is not its own.

An update that fails goes back by itself, and puts the copy back when it has to: the server answered nobody meanwhile, so
there is nothing to lose.

## The windows

A window asks its server which version it has, when it arrives and when the server comes back:

| The window | |
| --- | --- |
| older, the same number | works, and says that the server runs another version, with **Update** |
| older, another number | cannot work, and gets its update from the server all the same |
| the same | nothing |
| newer, the same number | works. What the server has not is said when it is asked for |
| newer, another number | cannot work: the server is to be updated, which is said |

**The package comes over the connection there is**, port 7161: nothing else to open, no web server. The window checks it
as it checks one from GitHub, so a server that was taken over can give nothing that we did not sign, nor an older
version. When the server has no package for this window, it is the same version from GitHub, if this computer reaches
it.

A `.deb`, a `.rpm`, a `.flatpak` or a disk image takes somebody's rights: the window puts it in a folder, checked, and
gives the command.

In a team GitHub is not asked, but for an administrator's window, which says that there is a newer release to give to
the server.

**What never changes.** A window of another number still says who it is (`team.Login`), and then may ask two things:
`UpdateOffer`, which version the server has with which files, and `UpdatePart`, a piece of one. These, the login and the
frame they travel in are frozen: `internal/server/testdata/frozen.txt` has the very bytes a window of the first version
says, and a test has today's server answer them. Without it a change of number would leave every window to be updated by
hand.

## Alone, without the Internet

Settings › General › **From a file…** takes the same file. The rest is as from GitHub.

## Weighed and set aside

- **Updating by itself, at night.** An update restarts a supervision, and a team chooses when.
- **A server that looks for new versions.** It is said to go nowhere by itself, and that is worth more than a notice.
- **An address on the server to download from in a browser.** A second port or a web server, and a page that anybody
  imitates.
- **Accepting two numbers at once.** Every call would have to be answered in two ways, for the time it takes to press a
  button. The number changes only when it must.
- **One image with PostgreSQL in it.** Two programs that are updated, backed up and stopped apart.
