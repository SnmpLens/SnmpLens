package scanplan

import (
	"cmp"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// Plan is a scan somebody has done again and again.
type Plan struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	On   bool   `json:"on"`
	// CIDR, Profiles and Timeout are the scan's, as a person asks for one: a profile is
	// its ID, "" for the default identifiers.
	CIDR     string   `json:"cidr"`
	Profiles []string `json:"profiles"`
	Timeout  int      `json:"timeout"`
	When     When     `json:"when"`
	// Group is the one of the targets that a device found goes to, and Add has it go there
	// with nobody asked.
	Group string `json:"group"`
	Add   bool   `json:"add,omitempty"`
	// Names are what its profiles and its group were called when it was last kept, to say
	// which of them is gone.
	Names map[string]string `json:"names,omitempty"`
}

const (
	// MostPlans is how many there may be.
	MostPlans = 64
	// MostWaiting is how many devices may wait for somebody, those of all the plans
	// together, and MostAdded how many a scan adds by itself: the rest wait.
	MostWaiting = 2000
	MostAdded   = 500
	maxName     = 80
)

// Why a plan cannot be kept as it is.
var (
	ErrNoName        = errors.New("a scan that is done again needs a name")
	ErrNoIdentifiers = errors.New("a scan needs identifiers to ask with")
	ErrTooMany       = errors.New("there are as many scans as there may be")
)

// Check gives the plan as it is kept, or why it cannot be. The network is whoever scans's
// to look at.
func (p Plan) Check() (Plan, error) {
	p.Name, p.CIDR = strings.TrimSpace(p.Name), strings.TrimSpace(p.CIDR)
	if r := []rune(p.Name); len(r) > maxName {
		p.Name = string(r[:maxName])
	}
	var once []string // in the order they are given: the first a device answers to is kept
	for _, id := range p.Profiles {
		if !slices.Contains(once, id) {
			once = append(once, id)
		}
	}
	p.Profiles = once
	switch {
	case p.Name == "":
		return p, ErrNoName
	case len(p.Profiles) == 0:
		return p, ErrNoIdentifiers
	}
	p.Timeout = min(max(p.Timeout, 1), 30)
	return p, p.When.Check()
}

// Found is a device a plan found that is no target: it waits for somebody, or is ignored.
type Found struct {
	Address string `json:"address"`
	// Plan is the one it was found by, and Credential the identifiers it answered to.
	Plan        string    `json:"plan"`
	Credential  string    `json:"credential,omitempty"`
	Name        string    `json:"name,omitempty"`
	ObjectID    string    `json:"objectId,omitempty"`
	Vendor      string    `json:"vendor,omitempty"`
	Description string    `json:"description,omitempty"`
	First       time.Time `json:"first"`
	Last        time.Time `json:"last"`
	Ignored     bool      `json:"ignored,omitempty"`
	// Same is the address of a target, or of another device found, that seems to be this
	// very one.
	Same string `json:"same,omitempty"`
	// Why is why a plan that adds by itself did not: one of the codes below, "" when it
	// adds none.
	Why string `json:"why,omitempty"`
}

const (
	// WhySame is another address of a device that is there already, WhyGone a target
	// somebody took away, and WhyMany one past MostAdded.
	WhySame = "same"
	WhyGone = "gone"
	WhyMany = "many"
)

// Plans are the plans, what they found, and which targets they have seen.
type Plans struct {
	Plans []Plan  `json:"plans"`
	Found []Found `json:"found,omitempty"`
	// Seen are the addresses each plan has seen that were targets: one that is no longer
	// was taken away by somebody, and is not added again behind their back.
	Seen map[string][]string `json:"seen,omitempty"`
}

// Plan is one of them, nil when it is gone.
func (p *Plans) Plan(id string) *Plan {
	if i := slices.IndexFunc(p.Plans, func(x Plan) bool { return x.ID == id }); i >= 0 {
		return &p.Plans[i]
	}
	return nil
}

// Remove takes a plan away, with what it found.
func (p *Plans) Remove(id string) {
	p.Plans = slices.DeleteFunc(p.Plans, func(x Plan) bool { return x.ID == id })
	p.Found = slices.DeleteFunc(p.Found, func(f Found) bool { return f.Plan == id })
	delete(p.Seen, id)
}

// Targets are the addresses of the targets, names resolved: what a device found is
// compared with.
type Targets map[string]bool

// Settle takes away what waited and is a target now, and says whether anything did.
func (p *Plans) Settle(targets Targets) bool {
	was := len(p.Found)
	p.Found = slices.DeleteFunc(p.Found, func(f Found) bool {
		if !targets[f.Address] {
			return false
		}
		p.see(f.Plan, f.Address)
		return true
	})
	return len(p.Found) != was
}

// Added says that a plan has added these to the targets.
func (p *Plans) Added(plan string, list []Found) {
	for _, f := range list {
		p.see(plan, f.Address)
	}
}

func (p *Plans) see(plan, address string) {
	if p.Seen == nil {
		p.Seen = map[string][]string{}
	}
	if i, ok := slices.BinarySearch(p.Seen[plan], address); !ok {
		p.Seen[plan] = slices.Insert(p.Seen[plan], i, address)
	}
}

// Ignore has some devices ignored by the plan that found them, or wait again.
func (p *Plans) Ignore(of []Key, ignored bool) {
	for i := range p.Found {
		if f := &p.Found[i]; slices.Contains(of, f.Key()) {
			f.Ignored = ignored
		}
	}
}

// Key is what a device found is known by.
type Key struct {
	Plan    string `json:"plan"`
	Address string `json:"address"`
}

// Key is this one's.
func (f Found) Key() Key { return Key{f.Plan, f.Address} }

// Answer is a device that answered a scan.
type Answer struct {
	Address, Credential                 string
	Name, ObjectID, Vendor, Description string
	// Started is when it says that it started, and Own are the addresses it says it has:
	// what tells two addresses of one device from two devices.
	Started time.Time
	Own     []string
}

// sameStart is how far apart two answers of one device may put its start.
const sameStart = 5 * time.Second

// is says that two answers seem to be one device's. A name alone says nothing: a
// building's switches may all have the one they came with.
func (a Answer) is(b Answer) bool {
	if slices.Contains(a.Own, b.Address) || slices.Contains(b.Own, a.Address) {
		return true
	}
	return a.Name != "" && a.Name == b.Name && a.ObjectID == b.ObjectID &&
		!a.Started.IsZero() && !b.Started.IsZero() && a.Started.Sub(b.Started).Abs() <= sameStart
}

// Fresh are those of the answers whose device this plan has nothing of yet: the ones to be
// asked what addresses they have.
func (p *Plans) Fresh(plan string, answers []Answer, targets Targets) []int {
	var out []int
	for i, a := range answers {
		if !targets[a.Address] && p.held(plan, a.Address) == nil {
			out = append(out, i)
		}
	}
	return out
}

// held is what there is of a device for a plan: what it found itself, or what waits since
// another one found it.
func (p *Plans) held(plan, address string) *Found {
	var other *Found
	for i := range p.Found {
		switch f := &p.Found[i]; {
		case f.Address != address:
		case f.Plan == plan:
			return f
		case !f.Ignored:
			other = f
		}
	}
	return other
}

// Outcome is what came of what a scan found.
type Outcome struct {
	Counts
	// Add are the ones to add to the targets, and Wait those that are new and wait.
	Add, Wait []Found
	// Left is how many there was no room for among those that wait.
	Left int
}

// Take puts what a scan of a plan found where it goes. The targets are left alone,
// whatever is found of them.
func (p *Plans) Take(plan Plan, answers []Answer, targets Targets, now time.Time) Outcome {
	var out Outcome
	out.Answered = len(answers)
	answers = slices.Clone(answers)
	slices.SortFunc(answers, func(a, b Answer) int { return compareAddresses(a.Address, b.Address) })
	// there are the devices there is one address of already, by which another is known.
	var there []Answer
	fresh := map[int]bool{}
	for _, i := range p.Fresh(plan.ID, answers, targets) {
		fresh[i] = true
	}
	for i, a := range answers {
		if targets[a.Address] {
			out.Known++
			p.see(plan.ID, a.Address)
		}
		if !fresh[i] {
			there = append(there, a)
		}
	}
	for i, a := range answers {
		if f := p.held(plan.ID, a.Address); f != nil && !fresh[i] {
			f.Last, f.Credential = now, a.Credential
			f.Name, f.ObjectID, f.Vendor, f.Description = a.Name, a.ObjectID, a.Vendor, a.Description
		}
		if !fresh[i] {
			continue
		}
		out.New++
		f := Found{
			Address: a.Address, Plan: plan.ID, Credential: a.Credential,
			Name: a.Name, ObjectID: a.ObjectID, Vendor: a.Vendor, Description: a.Description,
			First: now, Last: now,
		}
		for _, own := range a.Own {
			if targets[own] {
				f.Same = own
			}
		}
		if j := slices.IndexFunc(there, a.is); f.Same == "" && j >= 0 {
			f.Same = there[j].Address
		}
		there = append(there, a)
		if plan.Add {
			_, seen := slices.BinarySearch(p.Seen[plan.ID], a.Address)
			switch {
			case seen:
				f.Why = WhyGone
			case f.Same != "":
				f.Why = WhySame
			case len(out.Add) == MostAdded:
				f.Why = WhyMany
			default:
				out.Add = append(out.Add, f)
				continue
			}
		}
		if len(p.Found) >= MostWaiting {
			out.Left++
			continue
		}
		p.Found = append(p.Found, f)
		out.Wait = append(out.Wait, f)
	}
	out.Counts.Added = len(out.Add)
	return out
}

func compareAddresses(a, b string) int {
	x, errX := netip.ParseAddr(a)
	y, errY := netip.ParseAddr(b)
	if errX != nil || errY != nil {
		return cmp.Compare(a, b)
	}
	return x.Compare(y)
}
