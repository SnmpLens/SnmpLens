---
paths:
  - "internal/agent/**"
  - "internal/mcpserver/**"
  - "internal/app/agent*.go"
  - "internal/localctl/**"
  - "internal/native/{assistant*,proposal,deeds,agent}.go"
  - "design/mcp.md"
---

# What an agent proposes, and what it asks of the window

**A new feature is within an agent's reach or says why it is not** (`design/mcp.md`, step 12). Reading it goes in the tool that
is about it already, or in a new one only when none is; changing it is a proposal. The settings, the destinations and their
rules, the accounts, the backup and any deletion stay the person's.

**One rule, two callers.** What a proposal comes to is worked out by one function: `Check…` calls it in the agent's process,
to answer, and `Lifecycle.Plan…` in the window, from the proposal alone (`internal/app/agentoffers.go`). Nothing the agent's
process found is handed to the window. The types and their bounds are `internal/agent/offers.go`'s, read by both.

**A card is `proposal`, and most of them are a `deed`** (`internal/native/deeds.go`): a title, its rows, a button, what doing it
comes to. A new kind of proposal is a tool in `internal/mcpserver/offers.go`, whose output embeds `offered`, and a deed. A
failure leaves the card there to press; one that cannot be done says why with nothing to press, and the agent is told.

**An agent is told of the granted devices and how many others there are**, in what stops with a device too
(`AgentReader.Outage`, `ofGranted`): its answer is the window's, less their names. What is asked of devices only because nobody
ever read the map is a fallback of a question, never of a proposal, which would wait for it.

**An agent connected from outside proposes when `Access.Proposes` says so.** The same tools are added to its session and taken
away as that changes (`outside.follow`), its process hands each to the window by `WindowAnswers.Offer`, and `TakeOffers` gives
it to the panel. That runs on the channel's goroutine: it decides whether it can be shown, posts, and calls nothing of the
offers back. The window never opens over what the person does, a locked one takes none, and a card's button answers
`armAfter` later. What became of it is `OfferBecame`, read by the `proposals` tool, and never said in a question of the
Assistant, who proposed nothing.

**`localctl` has two lines a directory**: `Engine`, the supervision's, and `Window`, for what only a window has, the simulated
devices and the offers. `WindowAnswers`' exported methods are all that can be asked of it, and it answers no credential. On a
server there is no simulated device (`ErrSimulatorHere`).

**A server of an earlier version refuses an agent what this one marks** (`agent: true` in `rights`): `ForAgent` says so, and a
tool that merely adds what is refused goes on without it (`AgentSession.Unsaid`).

**`agent.Places` is held to `docPlaces`** by a test: a new tab, dialog or section of the settings is a line there too.

**What the model reads is measured**: the names, the descriptions and what the tools take are read at every question, and the
answers' schemas are not. A description says what the tool answers and when to call it, and no field says twice what its name
says. A schema of another package given to two tools is counted twice.
