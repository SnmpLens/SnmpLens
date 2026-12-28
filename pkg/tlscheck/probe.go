package tlscheck

import (
	"context"
	"errors"
	"iter"
	"slices"
	"strings"
	"sync"
	"time"
)

// versions are what is asked for, the newest first.
var versions = []Version{{Name: "TLS 1.3", number: tls13}, {Name: "TLS 1.2", number: tls12}, {Name: "TLS 1.1", number: tls11},
	{Name: "TLS 1.0", number: tls10}, {Name: "SSL 3", number: ssl30}}

// maxSuites is how many ciphers are asked for at once: some servers hang up at a longer list.
const maxSuites = 100

// errUnsure is a server that hangs up without a word, when it is not known yet whether it
// does that to refuse.
var errUnsure = errors.New("the server hangs up without a word")

// probe finds what the server takes. met says that an ordinary client connected, and refusal
// why it did not.
func (c *check) probe(ctx context.Context, met bool, refusal error) {
	c.tell(true, func(r *Report) { r.Versions = slices.Clone(versions) })
	first := make([]*answer, len(versions))
	unsure := make([]error, len(versions))
	try := func(i int) { first[i], unsure[i] = c.accepts(ctx, versions[i].number) }
	if met {
		// The version that is known to work goes first, to know afterwards what a silence means.
		works := 1
		c.mu.Lock()
		if r := c.report.Connection; r == nil || r.Version == versions[0].Name {
			works = 0
		}
		c.mu.Unlock()
		try(works)
		together(len(versions), func(i int) {
			if i != works {
				try(i)
			}
		})
	} else {
		together(len(versions), try)
	}
	for i := range versions {
		if errors.Is(unsure[i], errUnsure) && c.known() != nil {
			try(i)
		}
	}
	if ctx.Err() != nil {
		return
	}
	any := slices.ContainsFunc(first, func(a *answer) bool { return a != nil })
	if !any && !met {
		c.none(refusal, unsure)
		return
	}
	if !met && refusal != nil && (first[0] != nil || first[1] != nil) {
		c.tell(false, func(r *Report) { r.Refusal = refusal.Error() })
	}
	together(3, func(lane int) {
		switch {
		case lane == 0 && first[0] != nil:
			c.newest(ctx, first[0])
		case lane == 1 && first[1] != nil:
			c.older(ctx, 1, first[1], nil)
		case lane == 2 && first[0] != nil:
			c.groups(ctx, hello{version: tls13, suites: numbers(suites13), groups: ids(groups13), name: asked(c.name), empty: true})
		}
	})
	// Then the oldest, with what is left: they seldom have a cipher that the newer has not.
	above := 1
	for i := 2; i < len(versions); i++ {
		if first[i] == nil || ctx.Err() != nil {
			continue
		}
		var than *Version
		c.mu.Lock()
		if v := c.report.Versions[above]; len(v.Suites) > 0 {
			than = &v
		}
		c.mu.Unlock()
		c.older(ctx, i, first[i], than)
		if than == nil || than.As == "" && c.version(i).As == "" {
			above = i
		}
	}
	if first[0] == nil {
		c.oldGroups(ctx)
	}
}

// together does n things at once.
func together(n int, do func(int)) {
	var all sync.WaitGroup
	for i := range n {
		all.Go(func() { do(i) })
	}
	all.Wait()
}

// none is a server of which nothing was accepted.
func (c *check) none(refusal error, unsure []error) {
	code, said := "noTLS", ""
	if refusal != nil {
		said = refusal.Error()
	}
	quiet := true
	for _, err := range unsure {
		quiet = quiet && errors.Is(err, errUnsure)
	}
	var not alert
	switch {
	case errors.Is(refusal, errNotTLS):
		code = "notTLS"
	case quiet && timedOut(refusal):
		code, said = "mute", ""
	case errors.As(refusal, &not) && not.code == alertName || refusal != nil && strings.Contains(refusal.Error(), "unrecognized name"):
		code, said = "unknownName", ""
	}
	c.tell(true, func(r *Report) {
		r.Failed, r.Detail = code, said
		if code == "notTLS" || code == "mute" {
			r.Versions = nil
		}
	})
}

func (c *check) known() *hello {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sure
}

func (c *check) version(i int) Version {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.report.Versions[i]
}

// change writes a version of the report anew, since those that were given are not touched.
func (c *check) change(now bool, i int, how func(*Version)) {
	c.tell(now, func(r *Report) {
		r.Versions = slices.Clone(r.Versions)
		how(&r.Versions[i])
	})
}

// accepts says whether a version is taken: with what a server is likely to have, then with
// all the rest.
func (c *check) accepts(ctx context.Context, version uint16) (*answer, error) {
	i := slices.IndexFunc(versions, func(v Version) bool { return v.number == version })
	h := c.hello(version, numbers(common))
	h.deflate = true
	if version == tls13 {
		h.suites = numbers(suites13)
	}
	a, err := c.ask(ctx, h)
	if a == nil && version != tls13 && refusedSuites(err) {
		h.suites = numbers(rare)[:maxSuites]
		a, err = c.ask(ctx, h)
	}
	state := Accepted
	switch {
	case a != nil:
		if a.compressed {
			c.tell(true, func(r *Report) { r.Compressed = true })
		}
	case errors.As(err, new(alert)) || errors.Is(err, errOther):
		state = Refused
	default:
		state = Unknown
	}
	if ctx.Err() == nil {
		c.change(true, i, func(v *Version) { v.State = state })
	}
	if a != nil {
		return a, nil
	}
	return nil, err
}

// refusedSuites says that a refusal may be of the ciphers, and not of the version.
func refusedSuites(err error) bool {
	var no alert
	return errors.As(err, &no) && no.code != 70
}

func (c *check) hello(version uint16, suites []uint16) hello {
	h := hello{version: version, suites: suites, groups: ids(curves), name: asked(c.name)}
	if version == tls13 {
		h.groups = ids(groups13)
	}
	return h
}

// errOther is a server that answers with something else than what it was asked for: an older
// version.
var errOther = errors.New("the server answers in another version")

// ask sends a hello and gives the answer when the server takes it, an alert or errOther when
// it refuses, and another error when nobody knows.
func (c *check) ask(ctx context.Context, h hello) (*answer, error) {
	// lost is how many times what it takes was not taken either, which alone says that it has
	// had enough: while it goes on answering, what it dropped is asked again.
	hung, lost := 0, 0
	for tries := 0; tries < 12 && lost < 4; tries++ {
		a, err := c.once(ctx, h)
		if err == nil || errors.As(err, new(alert)) || errors.Is(err, errOther) {
			return a, err
		}
		if ctx.Err() != nil || errors.Is(err, errSpent) || errors.Is(err, errCut) || errors.Is(err, errStrange) {
			return nil, err
		}
		// It hung up, or said nothing. Some refuse that way, others have had enough of all these
		// connections, and a busy one drops some: a cipher it has would be missing for that. So
		// it is a refusal once it was done again, and one that was taken before is still taken.
		sure, heard := c.known(), !errors.As(err, new(notAsked))
		if sure == nil && (tries == 2 || timedOut(err)) {
			return nil, errUnsure
		}
		if sure != nil && heard && hung+1 >= c.hangs() {
			return nil, alert{alertHandshake}
		}
		if again := c.still(ctx, sure); again == nil {
			if heard && timedOut(err) {
				return nil, alert{alertHandshake}
			}
			if heard {
				hung++
			}
			continue
		}
		lost++
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	c.tell(true, func(r *Report) { r.Cut = true })
	return nil, errCut
}

// still says whether what was taken before is taken again: nil when it is.
func (c *check) still(ctx context.Context, sure *hello) error {
	if sure == nil {
		return errUnsure
	}
	_, err := c.once(ctx, *sure)
	return err
}

// hangs is how many times a server has to hang up for that to be its answer: more for one
// that has said no in an alert, as it should.
func (c *check) hangs() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alerts {
		return 3
	}
	return 2
}

// errStrange is an answer with a cipher that was not asked for: nothing more can be learnt so.
var errStrange = errors.New("the server chose a cipher that it was not offered")

func (c *check) once(ctx context.Context, h hello) (*answer, error) {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if _, err := conn.Write(h.record()); err != nil {
		return nil, err
	}
	a, err := read(conn)
	if errors.As(err, new(alert)) {
		c.mu.Lock()
		c.alerts = true
		c.mu.Unlock()
	}
	switch {
	case a == nil:
		return nil, err
	case a.version != h.version:
		return nil, errOther
	case !slices.Contains(h.suites, a.suite):
		return nil, errStrange
	}
	c.learn(h, a)
	return a, nil
}

// learn keeps what an answer says beside the cipher.
func (c *check) learn(h hello, a *answer) {
	c.show(a.certificates)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sure == nil {
		c.sure = &h
	}
	r := &c.report
	// Those of the ciphers that are said to be broken by themselves are left out: OpenSSL takes
	// a prime of 1024 bits for an anonymous one whatever it was given for the others.
	if why := known[a.suite].Why; a.prime > 0 && why != Anonymous && why != Export && (r.Prime == 0 || a.prime < r.Prime) {
		r.Prime = a.prime
	}
	if h.version < tls13 && r.Renegotiation != "unsafe" {
		r.Renegotiation = "safe"
		if !a.renegotiation {
			r.Renegotiation = "unsafe"
		}
	}
	if a.client && r.Client == nil {
		r.Client = &Client{Authorities: a.authorities}
	}
	if g, ok := groupOf(a.group); ok && !slices.ContainsFunc(r.Groups, func(o Group) bool { return o.ID == g.ID }) {
		r.Groups = append(slices.Clone(r.Groups), g)
		slices.SortFunc(r.Groups, func(a, b Group) int { return place(a.ID) - place(b.ID) })
	}
}

// newest finds the ciphers of TLS 1.3.
func (c *check) newest(ctx context.Context, first *answer) {
	c.suites(ctx, 0, first, numbers(suites13))
	c.order(ctx, 0)
}

// older finds those of an older version, i in versions. than is the version above, whose
// ciphers are known: when there are not connections enough left to ask for each again, only
// what it has not is asked for.
func (c *check) older(ctx context.Context, i int, first *answer, than *Version) {
	if than == nil {
		c.suites(ctx, i, first, numbers(common), numbers(rare))
		c.order(ctx, i)
		return
	}
	theirs := numbers(than.Suites)
	missing := func(list []uint16) []uint16 {
		return slices.DeleteFunc(slices.Clone(list), func(id uint16) bool { return slices.Contains(theirs, id) })
	}
	likely, rest := missing(numbers(common)), missing(numbers(rare))
	var fit []uint16
	for _, s := range than.Suites {
		if beforeTLS12(s.Name) {
			fit = append(fit, s.ID)
		}
	}
	if !c.kept(i, len(fit)+3) && len(fit)+len(likely) <= maxSuites {
		// All in one list, or the order they are found in would not be the server's.
		c.suites(ctx, i, first, append(fit, likely...), rest)
		c.order(ctx, i)
		return
	}
	if c.suites(ctx, i, nil, append(likely, rest...)) || ctx.Err() == nil && !c.gone() {
		c.change(true, i, func(v *Version) { v.As = than.Name })
	}
}

// beforeTLS12 says that a suite can be used before TLS 1.2, which brought the digests chosen
// by the suite and the ciphers that seal by themselves.
func beforeTLS12(name string) bool {
	for _, end := range []string{"_SHA256", "_SHA384", "_CCM", "_CCM_8"} {
		if strings.HasSuffix(name, end) {
			return false
		}
	}
	return true
}

// suites asks for lists of ciphers, in as many hellos as they need, each again without the
// one that was chosen until the server has no more of it. first is an answer had already to
// the first list. It says whether it went to the end.
func (c *check) suites(ctx context.Context, i int, first *answer, lists ...[]uint16) bool {
	for left := range pieces(lists) {
		for len(left) > 0 {
			if c.kept(i, 1) {
				c.change(true, i, func(v *Version) { v.Partial = true })
				return false
			}
			a := first
			if first = nil; a == nil || !slices.Contains(left, a.suite) {
				var err error
				if a, err = c.ask(ctx, c.hello(versions[i].number, left)); a == nil {
					if errors.As(err, new(alert)) || errors.Is(err, errOther) {
						break
					}
					if ctx.Err() == nil {
						c.change(true, i, func(v *Version) { v.Partial = true })
					}
					return false
				}
			}
			left = slices.DeleteFunc(slices.Clone(left), func(id uint16) bool { return id == a.suite })
			c.change(false, i, func(v *Version) { v.Suites = append(slices.Clone(v.Suites), known[a.suite]) })
		}
	}
	return true
}

// kept says that n more connections would take those left for the versions older than i: a
// server with every cipher there is would use them all for one version, and nothing would be
// known of the others.
func (c *check) kept(i, n int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	after := 0
	for _, v := range c.report.Versions[i+1:] {
		if v.State == Accepted {
			after++
		}
	}
	return c.report.Asked+n+4*after > MaxConnections
}

func (c *check) gone() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.report.Cut
}

// pieces are the lists, cut where a server might hang up.
func pieces(lists [][]uint16) iter.Seq[[]uint16] {
	return func(yield func([]uint16) bool) {
		for _, list := range lists {
			for piece := range slices.Chunk(list, maxSuites) {
				if !yield(piece) {
					return
				}
			}
		}
	}
}

// order finds who chooses: the same ciphers are asked for the other way round. When it is the
// client, they are put with the best first, since the order they were found in is this
// package's own. Those of rare come after the others whatever the server prefers.
func (c *check) order(ctx context.Context, i int) {
	v := c.version(i)
	found := numbers(v.Suites)
	if len(found) < 2 || v.Partial {
		return
	}
	back := slices.Clone(found)
	slices.Reverse(back)
	// Some servers prefer ChaCha20 to AES for a client that does not begin with AES-GCM, as one
	// does whose processor has no help for it: such a preference is not the client's order.
	slices.SortStableFunc(back, func(a, b uint16) int { return leaning(a) - leaning(b) })
	if back[0] == found[0] {
		back = append(back[1:], back[0])
	}
	a, _ := c.ask(ctx, c.hello(v.number, back))
	if a == nil {
		return
	}
	switch a.suite {
	case found[0]:
		c.change(true, i, func(v *Version) { v.Order = ByServer })
	case back[0]:
		c.change(true, i, func(v *Version) {
			v.Order, v.Suites = ByClient, slices.Clone(v.Suites)
			slices.SortStableFunc(v.Suites, func(a, b Suite) int { return int(a.Grade) - int(b.Grade) })
		})
	}
}

func leaning(id uint16) int {
	switch name := known[id].Name; {
	case strings.Contains(name, "_GCM_"):
		return 0
	case strings.Contains(name, "CHACHA20"):
		return 2
	}
	return 1
}

// groups finds what the keys can be made with, as suites does. learn keeps them.
func (c *check) groups(ctx context.Context, h hello) {
	for len(h.groups) > 0 {
		a, _ := c.ask(ctx, h)
		if a == nil || !slices.Contains(h.groups, a.group) {
			return
		}
		h.groups = slices.DeleteFunc(slices.Clone(h.groups), func(id uint16) bool { return id == a.group })
		c.tell(false, func(*Report) {})
	}
}

// oldGroups finds the curves of a server that has no TLS 1.3. The others have the same in
// their older versions, and are not asked twice.
func (c *check) oldGroups(ctx context.Context) {
	for i := 1; i < len(versions)-1; i++ {
		v := c.version(i)
		var with []uint16
		for _, s := range v.Suites {
			// The curve of an ECDSA certificate has to be among those that are offered: taken out,
			// the server has no certificate left to show.
			if strings.HasPrefix(s.Name, "TLS_ECDHE_RSA") || strings.HasPrefix(s.Name, "TLS_ECDH_anon") {
				with = append(with, s.ID)
			}
		}
		if len(with) > 0 {
			c.groups(ctx, hello{version: v.number, suites: with, groups: ids(curves), name: asked(c.name)})
			return
		}
	}
}
