# One SnmpLens for a team

Issue #376 asks for a server several people share: the same targets, one supervision, who is handling what, and rights.
This is the plan. Nothing of it is merged. A prototype of its first step was made before writing it, to answer one
question — does the window stay fluid when what it shows is far away — and what it measured is below.

Somebody alone changes nothing: no server, no account, no port open. Team mode is a choice, and in it the computer's own
supervision is off.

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

Three things go to the server. Everything else — the MIBs, names, layout, drawing — stays in the window.

1. **The supervision**, through the `Switch` that already sends the window's calls to the system service (`service.go`,
   `internal/remote`).
2. **The documents a team shares**: the settings without their credentials and without what is a person's own (theme,
   language, notifications of the desktop), and the network maps. The window keeps a copy, so reading them never waits.
3. **What is asked of a device**, by its target: no address, no community, no user goes with the question.

**What changed is sent, never the document.** The settings are one document written whole, so the last of two people
would undo the first. A change carries its fields, and the target list its lines, one by one. It is shown at once and
taken back if the server refuses it.

## Who may do what

| | Reader | Operator | Administrator |
| --- | --- | --- | --- |
| See devices, dashboards, events, history; read a device | yes | yes | yes |
| Acknowledge, take an event in charge, start and stop a session, name and arrange targets, draw maps | | yes | yes |
| Add or remove a target, choose its identifiers or its port | | | yes |
| Destinations, rules, trap listener, accounts, deleting history | | | yes |
| Write to a device (SET) | a right of its own, given to nobody by default, administrators included | | |

- **Refused unless listed.** Each method says the least role it needs, and one nobody listed is refused to all.
- **Whoever may add an address may be given the community.** The server asks the address with the identifiers it holds,
  and SNMPv1 and v2c send theirs in clear: add your own computer, listen, and you have it. So only listed targets are
  asked, and listing one is the administrator's. The first version of the prototype had that hole, for readers too.
- **Rights by group of targets come after the roles**, in a step of their own. They cut every answer: events, sessions,
  history, maps, the target list. `AgentReader` does it for the agent and is the model.
- **Who did what is written**: the person, the action, the target, never the values. Acknowledging has no author today
  (`events.acked` is 0 or 1), nor has the query history: both gain one.
- **"Taken by"** is beside acknowledged, and is what #376 asked for most: an event says who is on it.

## Coming in

- **TLS 1.3 and nothing else.** The server makes its certificate the first time and prints its fingerprint, which the
  window asks to be compared once and then holds it to; one from the organisation's authority takes its place.
- **No default password.** The first start makes one administrator with a password drawn at random, said once.
- **Accounts of its own first** (Argon2id, `accounts.json`), then **LDAP and Active Directory**, then **OpenID Connect**
  (Entra ID, Google, Keycloak), whose second factor is theirs. Groups of the directory give the roles. RADIUS if asked.
- **One local administrator stays** for the day the directory is down.
- **An account taken away is out at once**: the role is read again at each call. The prototype reads it at login only.
- **Guessing is slowed by address and by name**, and never holds up the others.

## Versions

A window and its server must be of one version today, as the window and the service are, since they are one executable.
With ten windows that is an update made everywhere the same day. The calls between them get a number of their own, held
to their signatures by a test as `bound.txt` holds the renderer's: versions that share it work together, and a window
that does not says which version to install.

## What the prototype measured

A window driven page by page against a server on the same computer, over TLS, everything held back to pretend a distance:
eight simulated devices, 23 pages, 920 frames. The time is that of laying a frame out, without the graphics card.

| There and back | Median frame | 99 % under | To open, connected and read | WALK of 8 devices, 2 332 objects |
| --- | --- | --- | --- | --- |
| 50 ms | 1.0 ms | 7.2 ms | 0.65 s | 0.25 s |
| 100 ms | 1.2 ms | 8.1 ms | 1.3 s | 0.24 s |
| 200 ms | 1.2 ms | 6.0 ms | 2.4 s | 0.45 s |

- **No frame waits for the server.** The window already asked everything aside but five methods, which read the settings
  or the computer itself. Distance shows when something is opened, not while it is used.
- **The slowest frames, up to 100 ms, are a target being renamed**, and are the disk: the settings are written and synced
  in the frame that changes them. Alone it is the same write, 21 ms at worst here. It should leave the frame.
- **Opening a large server is too heavy as it is.** With 65 sessions and a day of readings, the window is sent 72 MB in 11
  to 18 s, at any distance; the server reading them for itself takes 5.7 s. Asked for the newest 450 readings of each
  curve and no more, it is 2.5 MB in 1.5 s, the first session after 0.1 s. That comes with step 1.
- **The map follows no neighbour that is not a target**, since a window may not have one asked. Its round has to be the
  server's, which is better anyway: one round for ten windows.

Not measured: a real network with its losses, macOS and Windows, several windows working at once for hours, a server of
hundreds of devices driven page by page.

**What it does not carry**: SET, discovery, sending traps, trap users, credentials changed from a window, presets, MIBs
and map pictures (each window has its own), the simulator, coming back after a lost connection, any screen of its own —
the server is named on the command line.

## Steps

Each is several pull requests, and each is useful if the next is never made.

1. **The server and the window.** Accounts, roles, shared targets, "taken by", the audit log, reconnecting, the newest
   readings alone, the map's round on the server, a page to connect and one for the accounts. Then rights by group.
2. **The directory**: LDAP and Active Directory, then OpenID Connect.
3. **The window in a browser**, compiled to WebAssembly as the demo is (`wasm-demo.md`), against the same server with the
   same rights. 19 MB to load the first time, no screen reader, awkward on a telephone.
4. **A light web interface, in a repository of its own**, if step 3 is not enough: dashboards, events, the state of the
   devices; a telephone, a screen reader, a wall. It starts from the classic window's Svelte code, which is moved there
   with its history when it leaves this repository, and does not try to equal the native window.

SQLite is enough for one server. PostgreSQL is for several, which nobody has asked for.

## What it costs

A server holds the access to every device of its owner, and is reachable. It needs its updates applied quickly, its
defaults to be right, and somebody other than its author to read the parts that let people in before it is called ready.
