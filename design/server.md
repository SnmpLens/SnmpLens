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
                                    supervision, journal, history (SQLite)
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

Three things go to the server. Everything else — the MIBs, names, layout, drawing, a ping, the IP scan — stays in the
window.

1. **The supervision**, through the `Switch` that already sends the window's calls to the system service (`service.go`,
   `internal/remote`).
2. **The documents a team shares**: the settings without their credentials and the network maps. The window keeps a copy,
   so reading them never waits.
3. **What is asked of a device**, by its target: no address, no community, no user goes with the question.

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

## Coming in

- **TLS 1.3 and nothing else.** The server makes its certificate the first time and says its fingerprint, which each
  person compares once with what their window shows; the window then takes that certificate and no other. One from an
  authority the computer knows needs no comparing, and is read again when it is renewed.
- **No default password.** The first start makes one administrator with a password drawn at random, said once on the
  terminal. A service has no terminal, so it does not start before `snmplens server user add` made somebody.
- **Accounts of its own**, in one file beside its data (Argon2id). A person may stay signed in on a computer, which keeps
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

The person, where from, the action and what it was done to, never the values: `record.jsonl`, 8 MB a file and four older
ones, read in Settings › Server by the administrators. Those who were not let in are written apart: whoever tries
passwords for an evening would otherwise push the rest out.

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
- **On a machine with no desktop**: the server alone, one static file of some 30 MB, for amd64 and arm64.
- **Elsewhere** it runs in a terminal, or under whatever starts programs there: `server install` is for systemd alone.
- **A backup** is its directory, copied while it is stopped. The identifiers in it are sealed with a key that is beside
  them, as on any Linux, so the copy is to be kept as they would be.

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

SQLite is enough for one server. PostgreSQL is for several, which nobody has asked for.

## What it costs

A server holds the access to every device of its owner, and is reachable. It needs its updates applied quickly, its
defaults to be right, and somebody other than its author to read the parts that let people in (`internal/server`,
`internal/accounts`, `internal/team`) before it is called ready.
