package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What an agent connected from outside proposes (design/mcp.md, step 12). Its process checks a
// proposal as it does the Assistant's, then hands it to the window, which shows it in the same
// card and does nothing before the person presses its button.

// ErrOfferLocked is a proposal for a window nobody may use before they say who they are again.
var ErrOfferLocked = errors.New("SnmpLens's window is locked: the person unlocks it first")

// ErrOfferUnread is one the window makes nothing of.
var ErrOfferUnread = errors.New("SnmpLens's window cannot read this proposal")

// ErrOffersOff is a proposal from outside while the person lets none come.
var ErrOffersOff = errors.New("proposals from an agent connected from outside are switched off in SnmpLens: they are switched on in SnmpLens, Settings > Agent, by the person using it")

var (
	errOffersFull    = fmt.Errorf("%d proposals wait for the person already: they answer those first, in SnmpLens's window", maxOffersWaiting)
	errClassicOffers = errors.New("the window that is open is SnmpLens's classic one, which shows no proposal: the person changes to the other in Settings > General")
)

const (
	maxOffersWaiting = 10
	maxOffersKept    = 50
	// maxOfferSize is how much one may be: the file of a simulated device is the largest.
	maxOfferSize = 2 << 20
)

// What became of a proposal.
const (
	OfferWaiting  = "waiting for the person"
	OfferDone     = "done"
	OfferDeclined = "declined"
	OfferFailed   = "failed"
)

// Offered is a proposal that came from outside. Input is what the tool was given, as JSON.
type Offered struct {
	ID, Tool, Client, Input string
}

// OfferState is what became of one, Said by whoever did it.
type OfferState struct {
	ID    string    `json:"id"`
	Tool  string    `json:"tool"`
	At    time.Time `json:"at"`
	State string    `json:"state"`
	Said  string    `json:"said,omitempty"`
}

// offers are those since the window was opened.
type offers struct {
	mu   sync.Mutex
	take func(Offered) error
	list []OfferState
	last int
}

// MayOffer says whether an agent connected from outside may propose now.
func (r *AgentReader) MayOffer() bool {
	acc, err := r.access()
	return err == nil && acc.Proposes
}

// Offer hands a proposal that was checked to the window, and gives what it is known by.
func (r *AgentReader) Offer(ctx context.Context, tool, client string, input any) (string, error) {
	if !r.MayOffer() {
		return "", ErrOffersOff
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	return askWindow[string](ctx, r, "Offer", tool, client, string(raw))
}

// Offers are what was proposed since the window was opened, the last first.
func (r *AgentReader) Offers(ctx context.Context) ([]OfferState, error) {
	if !r.MayOffer() {
		return nil, ErrOffersOff
	}
	return askWindow[[]OfferState](ctx, r, "Offers")
}

// Offer takes a proposal for the person. What is allowed is read here as well: the window
// shows nothing on the word of whoever calls it.
func (w WindowAnswers) Offer(tool, client, input string) (string, error) {
	if !(&AgentReader{a: w.a}).MayOffer() {
		return "", ErrOffersOff
	}
	if len(input) > maxOfferSize {
		return "", errors.New("this proposal is too long to be shown")
	}
	o := &w.a.window.offers
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.take == nil {
		return "", errClassicOffers
	}
	waiting := 0
	for _, s := range o.list {
		if s.State == OfferWaiting {
			waiting++
		}
	}
	if waiting >= maxOffersWaiting {
		return "", errOffersFull
	}
	id := strconv.Itoa(o.last + 1)
	if err := o.take(Offered{ID: id, Tool: tool, Client: cutRunes(strings.Join(strings.Fields(client), " "), 80), Input: input}); err != nil {
		return "", err
	}
	o.last++
	o.list = append(o.list, OfferState{ID: id, Tool: tool, At: time.Now(), State: OfferWaiting})
	if len(o.list) > maxOffersKept {
		// The oldest that was answered: one that waits is still asked about.
		i := slices.IndexFunc(o.list, func(s OfferState) bool { return s.State != OfferWaiting })
		o.list = slices.Delete(o.list, i, i+1)
	}
	return id, nil
}

// Offers are those since the window was opened, the last first.
func (w WindowAnswers) Offers() []OfferState {
	o := &w.a.window.offers
	o.mu.Lock()
	defer o.mu.Unlock()
	out := slices.Clone(o.list)
	slices.Reverse(out)
	return out
}

// TakeOffers has what an agent connected from outside proposes shown by take, which refuses
// what it cannot read; the classic window never calls it. It is called on a goroutine of the
// channel's, and must not call the rest of this back.
func (l *Lifecycle) TakeOffers(take func(Offered) error) {
	o := &l.a.window.offers
	o.mu.Lock()
	defer o.mu.Unlock()
	o.take = take
}

// OfferBecame keeps what became of a proposal, for the agent that asks.
func (l *Lifecycle) OfferBecame(id, state, said string) {
	o := &l.a.window.offers
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := range o.list {
		if o.list[i].ID == id {
			o.list[i].State, o.list[i].Said = state, said
		}
	}
}
