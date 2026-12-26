# One SnmpLens for a team

Issue #376 asks for a server several people share: the same targets, one supervision, who is handling what, and rights.
This is the plan, and what became of its first step, which is built: the server, and the native window working on it.
How the code holds together is in `CLAUDE.md`, **The server**; this file says what was decided and why.

Somebody alone changes nothing: no server, no account, no port open. Team mode is a choice, and in it the computer's own
supervision is off. The classic window has none of it.

## The shape

```
 window (Windows, macOS, Linux) ──TLS──┐
 window in a browser (step 3) ──HTTPS──┤── snmplens server ── SNMP ── devices
 light web interface (step 4) ──HTTPS──┘        │
                                    accounts, roles, targets, identifiers,
                                    supervision, journal, history, record
                                          (SQLite, or PostgreSQL)
```

- **The server is this program** (`snmplens server`), the whole application with no window, and not the engine alone: it
  needs the settings, the secrets and the targets. One code asks the devices, whether a person is alone or not.
- **The API, the accounts and every check are in this repository.** An API kept elsewhere would need full access to this
  one, and a second set of checks beside the first. Another repository holds an interface and nothing else.
- **A window names a target. The identifiers are found on the server and never leave it**, as for the agent (`mcp.md`).

## Weighed and set aside

- **A shared file, or a shared folder**: two programs writing one SQLite database over a network share can corrupt it, and
  whoever reads the file has every credential.
- **SSH to the machine that runs the service**: quick to make, but everybody there is an operator with full rights, and
  each person needs an account on that system.
- **A bridge to Grafana**: dashboards, and nothing of the rest. It can still be done beside this.
- **Read-only web pages**: too little for whoever handles an alert, who needs to acknowledge it.
- **The whole interface again in HTML**: some 43 000 lines of the native window's 95 000 are screens the old Svelte
  interface never had. Two complete interfaces is one too many for one maintainer.

## Where it is cut

Four things go to the server. Everything else — naming, layout, drawing, a ping, the IP scan — stays in the window.

1. **The supervision**, through the `Switch` that already sends the window's calls to the system service (`service.go`,
   `internal/remote`).
2. **The documents a team shares**: the settings without their credentials and the network maps. The window keeps a copy,
   so reading them never waits.
3. **What is asked of a device**, by its target: no address, no community, no user goes with the question.
4. **The files everybody works with**: the MIBs, the pictures under the maps, the presets. A window has a copy of them.

**What changed is sent, never the document.** The settings are one document written whole, so the last of two people
would undo the first. A change carries its fields, and the target list its lines, one by one. It is shown at once and
taken back if the server refuses it.

**So is a form.** One account may be used from several computers, beside others, and two administrators may have the same
form open: each save carries what was changed in it, so the passphrase one has just typed is not undone by the other's
save of a name. A dashboard is one thing, and half of one arrangement and half of another is neither: whoever saves
second is told that it was saved meanwhile, by whom, and chooses. What somebody deleted is not made again by a save that
did not know, unless they say so. Of two people who take an event at once, the second is told that they were too late.

**What is a person's own stays on their computer**: the theme, the language, the notifications of the desktop, the
timeouts of their operations, which targets they have switched off, and of a map how they look at it — the grouping, the
layers, the folds, the traffic. Where its devices are, what it is called and its period are the team's. A reader's
arrangement of a map is on their screen only, and the line under the map says so.

## Who may do what

| | Reader | Operator | Administrator |
| --- | --- | --- | --- |
| See devices, dashboards, events, history; read a device; delete an entry of their own from the history | yes | yes | yes |
| Acknowledge, take an event in charge, make, start and stop a session, name and arrange targets, draw maps | | yes | yes |
| Add or remove a target, choose its identifiers or its port, look for devices | | | yes |
| Destinations, rules, trap listener, accounts, deleting a session, events or anybody's history | | | yes |
| Add or remove a preset, or a picture under a map | | yes | yes |
| Change the MIBs everybody has | a right of its own | a right of its own | yes |
| Write to a device (SET) | a right of its own, given to nobody by default, administrators included | | |

- **Refused unless listed.** Each method says the least role it needs, and one nobody listed is refused to all.
- **Whoever may add an address may be given the community.** The server asks the address with the identifiers it holds,
  and SNMPv1 and v2c send theirs in clear: add your own computer, listen, and you have it. So only listed targets are
  asked, whatever for, and listing one is the administrator's. A map asks the neighbours that are no target only when an
  administrator has said so (Settings › Server).
- **Whoever made a session may delete it for a minute**, which is what undoes a dashboard half made. A session read for
  longer has a history, and that is an administrator's to delete.
- **Groups of targets come on top of the role**: somebody held to some sees the sessions, events, maps, history and
  targets of those and nothing else. A session over two groups is seen by whoever sees both. An administrator is held to
  none.
- **"Taken by"** is beside acknowledged, and is what #376 asked for most: an event says who sees to it. Anybody who may
  acknowledge may take it, give it back, or take it over from somebody else.
- **What a role may not do is not hidden from the page's own buttons**: they are off, with the reason. It is hidden from
  rows, menus and small buttons, which would be a wall of things that are off.

## What it keeps, and where

Everything a server knows is in one relational database: the accounts and their computers, who did what, the targets,
the groups and the maps, the identifiers, the sessions with their readings, the events, the history. Two things are kept
out of it, because whoever has the database must not have them with it: **the key its identifiers are sealed with, and
the key of its certificate**.

- **SQLite, in a file of its directory**, when nothing is said: a small team has nothing to install and nothing to look
  after.
- **PostgreSQL, 14 or later**, when it is given an address: for whoever has one already, backs it up and watches over it,
  or wants the readings of thousands of ports kept for years. The link is in TLS and the certificate is checked, unless
  the address says otherwise or is this computer's.

One code, one list of tables, one list of changes for both, and every test of what is kept runs on the two. **Not
MySQL**: a change of its tables cannot be undone when it fails half way, which is exactly when it has to be, and a third
database is a third of every test for nothing the second does not do.

**What a team shares is in rows, and not in a document**: a target, a group, a map, the place of a device are a row each,
so renaming one target among five thousand writes one row, in the time of one.

**The tables change by numbered steps** (`pkg/database`). A server that starts applies those its database has not had, in
order, however many versions were skipped, each whole or not at all, and the database keeps the list: what was applied,
when, by which version (`snmplens server database`). A step that was released never changes: what is wanted next is
another one after it. A database of a later version is refused rather than guessed at. A window alone goes through the
same steps, so a database of v1.0.0 comes to today's by the one path the tests walk with a real one of each shape.

**The identifiers are sealed before they reach the database** (AES-256-GCM), with a key that is not in it. Where that key
is decides what a stolen disk is worth:

| The key is | Made by | Who opens a copy of the disk |
| --- | --- | --- |
| a file of the directory, `secrets.key` | the server, at its first start | whoever has the whole directory |
| a file given apart, a container's secret | you | whoever has that as well |
| a credential of systemd, sealed by the TPM | `snmplens server key seal` | nobody, away from this computer |

Another key in the place of one is all that a change is: the server that starts finds its identifiers sealed with the one
before, which is kept beside it as `.old`, and seals them again. A key that is lost takes the identifiers with it and
nothing else: `key forget`, then they are typed again. With the TPM no other computer ever opens it, not even one with
this disk in it: that is what it is for, and why a backup carries the key, under a passphrase.

**Readings, events and names are not sealed.** They are searched and added up by the database, which cannot do it on what
it cannot read. Whoever wants them hidden from a stolen disk encrypts the disk, or has a PostgreSQL that does.

**When the database does not answer**, what is read from the devices waits in memory, an event waits ten seconds, and what
would be written in the record is refused rather than done unrecorded. Windows stay connected and go on reading. The
first thing journalled once it is back is that it was away.

**Moving from one to the other** (`server database use`) copies every row, all from one instant, and keeps the one it
came from. A copy that was stopped is begun again, never worked from.

**A backup is one file** (`server backup`), made while the server runs: all of the above from one instant, with the key
and the certificate, sealed under a passphrase. It is the same whichever the database, and comes back in either, in the
same version or a later one. With the certificate comes the fingerprint, so no window has anything to compare again.

**Nothing is to be changed in the tables by hand while the server runs**: it has read the shared ones when it started and
does not read them again.

## The MIBs, for everybody

A server needs no MIB to do its work, and no Internet: it asks and keeps numbers, and it is each window that names them.
So that they all name them alike, **the server keeps the MIBs, the standard ones and those people add, and every window
has a copy of them all**. A window that comes in is told what changed, fetches that alone, holds each file to its
checksum, and goes on with its copy when the server is away. A MIB somebody adds, corrects in the editor, renames,
switches off or deletes is so for everybody a moment later: the names in every page, and the file somebody else has
open, which is shown as it is now, or left as they are writing it, with a word that says who changed it.

- **Changing them is a right of its own**, as writing to a device is. An administrator has it, and gives it to whoever
  looks after them. Whoever has it not reads them all the same, and what they write in the editor stays on their
  computer.
- **The twenty versions before are kept**, with who wrote each, and a file that was deleted comes back the same way.
  Saving over what somebody else has just written asks first, and says whose it is.
- **A person's own MIBs stay theirs**, for when they work alone. They are not mixed with the team's: one object under two
  names is two people who no longer talk of the same thing. The page says how many the team has not, and offers to give
  them.
- **One that is found on the Internet** is fetched by the computer of whoever asks, when it has the Internet, and shared
  from there. The server never goes out.
- **The pictures and the presets** go the same way, for the operators. Somebody held to some groups is given the pictures
  of what they see, and is not told of others.
- **From the server's own computer**, `snmplens server mib add` takes files, folders and ZIP archives, by the rules an
  import has in a window: a file goes under the name of the module it declares, of several versions one is kept, and the
  standard ones are not replaced.

They are in the database with everything else, so a backup has them. Twenty thousand files at most, and four gigabytes.

## Coming in

- **TLS 1.3 and nothing else.** The server makes its certificate the first time and says its fingerprint, which each
  person compares once with what their window shows; the window then takes that certificate and no other. One from an
  authority the computer knows needs no comparing, and is read again when it is renewed.
- **No default password.** The first start makes one administrator with a password drawn at random, said once on the
  terminal. A service has no terminal, so it does not start before `snmplens server user add` made somebody.
- **Accounts of its own**, in its database (Argon2id). A person may stay signed in on a computer, which keeps
  a token of its own, ended by a new password or by an administrator, and forgotten after thirty days without coming.
- **An account taken away is out at once**: who somebody is, is read again at each call.
- **Guessing is slowed by address and by name.** An address a name has already come in from is not held up by what others
  try, or anybody could keep a colleague out.
- **Later, a directory** (step 2): LDAP and Active Directory, then OpenID Connect (Entra ID, Google, Keycloak), whose
  second factor is theirs. Groups of the directory give the roles. RADIUS if asked. One local administrator stays for the
  day the directory is down.

## When the server is away

The window says so and since when, shows what it had, asks nothing, and tries again by itself: after a second, then two,
up to thirty. A map being arranged is written once it is back. Leaving a server, or closing the window, sends first what
was not sent, for three seconds at most.

## Who did what

The person, where from, the action and what it was done to, never the values: a table of the database, kept two years
and a million lines at most, read in Settings › Server by the administrators. Those who were not let in are counted
apart, ninety days and a hundred thousand lines: whoever tries passwords for an evening would otherwise push the rest
out. What is done at the server itself is in it too, with who ran the command: an account given, a backup made, a key
changed.

It is written before the answer is given. Whoever can write in the database can change it, administrators of the machine
included: a record nobody there can touch is one sent elsewhere as it is written, which is not made (see **Proposals**).

## Versions

A window and the system service must be of one version, since they are one executable. With ten windows that would be an
update made everywhere the same day. So what a window and a server say to each other has a number of its own
(`team.Number`), and versions that share it work together; a window that does not says which side is behind and which
version to install. A test lists every call, event and field that crosses, and fails on one that goes or changes while
the number is the same. Adding one is free.

## Running one

- **To try it**: `snmplens server --demo`, in a terminal, with simulated devices.
- **On Linux with systemd**: `snmplens server install`, as root: a service of its own, under an account of its own, with
  its data in `/var/lib/snmplens-server`. Port 7161 unless told. The `.deb` and the `.rpm` restart it when they are updated.
- **On a machine with no desktop**: the server alone, one static file of some 36 MB, for amd64 and arm64.
- **Elsewhere** it runs in a terminal, or under whatever starts programs there: `server install` is for systemd alone.
- **What it is told** is a flag or a variable, a flag first, so a container needs no file of settings:
  `SNMPLENS_DATA_DIR`, `SNMPLENS_LISTEN`, `SNMPLENS_DATABASE` and `SNMPLENS_DATABASE_PASSWORD_FILE`,
  `SNMPLENS_KEY_FILE`, `SNMPLENS_CERTIFICATE_FILE` and `SNMPLENS_CERTIFICATE_KEY_FILE`,
  `SNMPLENS_ADMIN_PASSWORD_FILE`, `SNMPLENS_BACKUP_PASSPHRASE_FILE`. A secret is always a file, never the variable
  itself: `docker inspect` and `/proc` show those to whoever may look. A name typed wrong is said in its log.
- **With PostgreSQL**, its directory holds what can be made again and the two keys, and those too can be given apart.

## What the prototype measured

A prototype was made before any of this, to answer one question: does the window stay fluid when what it shows is far
away? It was driven page by page against a server on the same computer, over TLS, everything held back to pretend a
distance: eight simulated devices, 23 pages, 920 frames. The time is that of laying a frame out, without the graphics
card.

| There and back | Median frame | 99 % under | To open, connected and read | WALK of 8 devices, 2 332 objects |
| --- | --- | --- | --- | --- |
| 50 ms | 1.0 ms | 7.2 ms | 0.65 s | 0.25 s |
| 100 ms | 1.2 ms | 8.1 ms | 1.3 s | 0.24 s |
| 200 ms | 1.2 ms | 6.0 ms | 2.4 s | 0.45 s |

- **No frame waits for the server.** The window already asked everything aside but five methods, which read the settings
  or the computer itself. Distance shows when something is opened, not while it is used.
- **The slowest frames, up to 100 ms, were a target being renamed**, and were the disk: the settings were written and
  synced in the frame that changed them, alone as well. They are written aside now, for everybody.
- **Opening a large server was too heavy.** With 65 sessions and a day of readings, the window was sent 72 MB in 11 to
  18 s, at any distance. It is given the newest 450 readings of each curve and no more, session by session: 2.5 MB in
  1.5 s, the first session after 0.1 s. A session's are asked for when it is first drawn, since then: a line that loses
  packets had been taking a minute to bring them all.
- **The map followed no neighbour that is not a target**, since a window may not have one asked. Its round is the
  server's now, one for all the windows that look at the same devices.

## What is not known, and what is left

**Never tried**: a real network with its losses, several windows working for hours, a server of hundreds of devices
driven page by page, a window on macOS or Windows, `server install` on a machine in use.

**Known, and left as it is**:
- Somebody who HAS an account can slow the server down or fill its memory: a window may have two thousand calls under way,
  of up to 32 MB each. What one question reads is bounded, how many are asked is not. They cannot write anything their
  role does not let them, and it is written who came in and from where.
- The history keeps the newest two thousand operations of everybody, so one person who sends many pushes the others' out.
  Who did what is not in it, and is not pushed out by that.
- What a colleague adds to the history is seen when the History tab is opened again: nothing tells the windows.
- An administrator sees the users the devices are asked as, and never a community or a passphrase: one typed again
  replaces the one there is, and nobody can read it back.
- `server install` is for Linux with systemd. Nothing is made for Windows or macOS until somebody asks.

## Steps

Each is several pull requests, and each is useful if the next is never made.

1. **The server and the window.** Done: accounts, roles, groups of targets, shared targets and maps, "taken by", who did
   what, coming back after a lost connection, the newest readings alone, the map's round on the server, a page to connect,
   one for the accounts and one for what was done.
2. **The directory**: LDAP and Active Directory, then OpenID Connect.
3. **The window in a browser**, compiled to WebAssembly as the demo is (`wasm-demo.md`), against the same server with the
   same rights. 19 MB to load the first time, no screen reader, awkward on a telephone.
4. **A light web interface, in a repository of its own**, if step 3 is not enough: dashboards, events, the state of the
   devices; a telephone, a screen reader, a wall. It starts from the classic window's Svelte code, which is moved there
   with its history when it leaves this repository, and does not try to equal the native window.

## Proposals

Weighed, and not made. Each is a decision of its own.

- **The record, sent elsewhere as it is written** (syslog, RFC 5424 over TLS, as the alerts already go): the one way to
  have a record that whoever holds the server cannot rewrite.
- **The assistant, and the agent's server** (`mcp.md`), in a team. A window on a server has neither: the agent's process
  reads this computer's own targets and MIBs, and not the team's. They would go through the person's own connection,
  with what that person may see and nothing more, read-only, only once an administrator has allowed it, and each question
  written in the record.
- **A second server that takes over from the first.** Two never work from one database at once, the second is refused:
  they would ask every device twice and send every alert twice. One that waits for the first to fall is a small step
  from there with PostgreSQL, and nobody has asked for it.

## What it costs

A server holds the access to every device of its owner, and is reachable. It needs its updates applied quickly, its
defaults to be right, and somebody other than its author to read the parts that let people in (`internal/server`,
`internal/accounts`, `internal/team`) before it is called ready.
