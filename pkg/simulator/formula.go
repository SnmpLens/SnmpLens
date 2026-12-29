package simulator

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A formula works a value out from what a device is set to: "2 + over(cpu1,
// 70)", "max(fan)". A stranger may have written it, so it is numbers, the four
// signs, > and <, brackets, names of the same file and eleven functions: no loop, no
// text, nothing that does not end.
//
// A control there are several of, one a fan, stands for the row's own; inside
// max, min, sum and mean it stands for all of them. Where they go by something
// else, as the ports of each member of a stack, a port's formula reads its
// member's, and a member's sums its own ports.

const (
	maxFormula = 1000
	// maxFormulaDepth bounds how deep brackets and functions go.
	maxFormulaDepth = 32
	// maxFormulaWork bounds what working out every formula of a model once
	// takes, in names and numbers read: rows over rows add up quickly.
	maxFormulaWork = 2_000_000
)

// formulaFunctions are the functions, with how many operands each takes; -1 is
// one or more.
var formulaFunctions = map[string]int{"max": -1, "min": -1, "sum": -1, "mean": -1, "over": 2, "under": 2, "is": 2, "since": 2, "if": 3, "round": 1, "draw": 2}

type symbolKind int

const (
	symParameter symbolKind = iota
	symControl
	symComputed
)

// symbol is what a name of a formula stands for.
type symbol struct {
	kind  symbolKind
	index int
	// each is the parameter there is one of it for, or -1.
	each int
}

// liveView is what a formula reads: a device's settings at one moment, the same
// for every value of a request.
type liveView struct {
	st  *liveState
	now time.Time
	// steady leaves out what a level swings by of itself.
	steady bool
	memo   map[[2]int]float64
}

// expr is a node of a formula; row is the row it is worked out for, from 1.
type expr interface {
	eval(v *liveView, row int) float64
}

// formula is a formula that was read.
type formula struct {
	src  string
	root expr
	// each is the parameter it is worked out for every row of, or -1.
	each int
	// controls are those it depends on, through computed values included.
	controls map[int]bool
	// measures says that it follows a level closely, where another only says
	// which side of a limit it is on.
	measures bool
	// ticks says that it reads the time, since a control came into a state.
	ticks bool
	// said are what it is made of as a person knows it: controls, computed values that
	// have a name, and what is in those that have none.
	said []formulaPart
}

// formulaPart is a control, or a computed value, by its index.
type formulaPart struct {
	computed bool
	index    int
}

func (f *formula) at(v *liveView, row int) float64 {
	x := f.root.eval(v, row)
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	return x
}

type numberNode float64

func (n numberNode) eval(*liveView, int) float64 { return float64(n) }

// latchNode is over or under with a third operand, how far back it has to come to be
// no longer so: without one, a value that trembles on a limit crosses it all day.
type latchNode struct {
	n              int // among the model's
	under          bool
	x, limit, back expr
}

func (n latchNode) eval(v *liveView, row int) float64 {
	x, limit, back := n.x.eval(v, row), n.limit.eval(v, row), n.back.eval(v, row)
	if n.under {
		x, limit, back = -x, -limit, -back
	}
	if x > limit || x > back && v.st.latched[[2]int{n.n, row}] {
		return 1
	}
	return 0
}

// latch is one of a model's, and what there is one of it for each of, or -1.
type latch struct {
	node latchNode
	each int
}

// latches are those that hold at t, for the state that follows st.
func (st *liveState) latches(t time.Time) map[[2]int]bool {
	var out map[[2]int]bool
	v := st.view(t)
	for _, l := range st.of.m.latches {
		for row := 1; row <= st.of.rows(l.each); row++ {
			if l.node.eval(v, row) != 0 {
				if out == nil {
					out = map[[2]int]bool{}
				}
				out[[2]int{l.node.n, row}] = true
			}
		}
	}
	return out
}

type rowNode struct{}

func (rowNode) eval(_ *liveView, row int) float64 { return float64(row) }

// placeNode is where a row is among those of its group, or which group that is.
type placeNode struct {
	each  int
	group bool
}

func (n placeNode) eval(v *liveView, row int) float64 {
	at := v.st.of.spot(n.each, row)
	if n.group {
		return float64(at.Of)
	}
	return float64(at.Place)
}

// drawNode is a number between two, drawn once for a device and a row: what
// makes two devices of a model two, and no port as busy as the next.
type drawNode struct {
	n      int // among the model's
	lo, hi expr
}

func (n drawNode) eval(v *liveView, row int) float64 {
	lo, hi := n.lo.eval(v, row), n.hi.eval(v, row)
	return lo + (hi-lo)*unit(v.st.of.seed+1<<28+uint64(n.n)<<12+uint64(row))
}

// refNode is a name: at is the row it says (psu.2), or 0 for the row's own. up is
// the parameter the row is of, plus one, for something there is one of for each
// group of those.
type refNode struct {
	sym symbol
	at  int
	up  int
}

// setting is the control and the row of it that f is for a row, when it is nothing
// but one.
func (f *formula) setting(row int) (at [2]int, ok bool) {
	ref, ok := f.root.(refNode)
	if !ok || ref.sym.kind != symControl || ref.up > 0 {
		return at, false
	}
	if ref.at > 0 {
		row = ref.at
	}
	return [2]int{ref.sym.index, row}, true
}

// row is which row of what it names it stands for.
func (n refNode) row(v *liveView, row int) int {
	switch {
	case n.sym.each < 0:
		return 1
	case n.at > 0:
		return n.at
	case n.up > 0:
		return v.st.of.spot(n.up-1, row).Of
	}
	return row
}

func (n refNode) eval(v *liveView, row int) float64 {
	switch n.sym.kind {
	case symParameter:
		return float64(v.st.of.counts[n.sym.index])
	case symControl:
		return v.control(n.sym.index, n.row(v, row))
	}
	return v.computed(n.sym.index, n.row(v, row))
}

// sinceNode is for how many seconds a control has been in a state, 0 while it is not.
type sinceNode struct {
	of    refNode
	state float64
}

func (n sinceNode) eval(v *liveView, row int) float64 {
	m := v.st.motions[n.of.sym.index][n.of.row(v, row)-1]
	if m.to != n.state {
		return 0
	}
	from := v.st.started
	if m.start.After(from) {
		from = m.start
	}
	return max(v.now.Sub(from).Seconds(), 0)
}

type signNode struct {
	op   byte
	a, b expr
}

func (n signNode) eval(v *liveView, row int) float64 {
	a, b := n.a.eval(v, row), n.b.eval(v, row)
	switch n.op {
	case '+':
		return a + b
	case '-':
		return a - b
	case '*':
		return a * b
	}
	if b == 0 {
		return 0
	}
	return a / b
}

type callNode struct {
	name string
	args []expr
}

func (n callNode) eval(v *liveView, row int) float64 {
	a := n.args[0].eval(v, row)
	switch n.name {
	case "round":
		return math.Round(a)
	case "if":
		if a != 0 {
			return n.args[1].eval(v, row)
		}
		return n.args[2].eval(v, row)
	}
	b := n.args[1].eval(v, row)
	if n.name == "over" && a > b || n.name == "under" && a < b || n.name == "is" && a == b {
		return 1
	}
	return 0
}

// severalNode is max, min, sum or mean. loops holds, for each operand, the
// parameter it is worked out for every row of, or -1; own says that those are
// the ones of the row's group.
type severalNode struct {
	name  string
	args  []expr
	loops []int
	own   []bool
}

// rows are those the operand i goes over, for a row.
func (n severalNode) rows(i int, v *liveView, row int) (from, to int) {
	if n.own[i] {
		return (row-1)*v.st.of.group[n.loops[i]] + 1, row * v.st.of.group[n.loops[i]]
	}
	return 1, v.st.of.counts[n.loops[i]]
}

func (n severalNode) eval(v *liveView, row int) float64 {
	var sum, best float64
	count := 0
	take := func(x float64) {
		if count == 0 || n.name == "max" && x > best || n.name == "min" && x < best {
			best = x
		}
		sum += x
		count++
	}
	for i, a := range n.args {
		if n.loops[i] < 0 {
			take(a.eval(v, row))
			continue
		}
		from, to := n.rows(i, v, row)
		for r := from; r <= to; r++ {
			take(a.eval(v, r))
		}
	}
	switch {
	case count == 0:
		return 0
	case n.name == "sum":
		return sum
	case n.name == "mean":
		return sum / float64(count)
	}
	return best
}

// parseFormula reads a formula of the file m is made from; each is the
// parameter it is worked out for every row of, or -1.
func (m *liveModel) parseFormula(src string, each int) (*formula, error) {
	return m.readFormula(src, formulaParser{each: each})
}

func (m *liveModel) readFormula(src string, p formulaParser) (*formula, error) {
	if strings.TrimSpace(src) == "" {
		return nil, errors.New("the formula is empty")
	}
	if len(src) > maxFormula {
		return nil, fmt.Errorf("a formula is at most %d characters", maxFormula)
	}
	toks, err := lexFormula(src)
	if err != nil {
		return nil, err
	}
	p.m, p.toks, p.loop, p.controls = m, toks, -1, map[int]bool{}
	root, err := p.sum()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.text != "" {
		return nil, t.unexpected()
	}
	if m.work += p.work * max(m.most(p.each), 1); m.work > maxFormulaWork {
		return nil, errors.New("the model's formulas go over too many rows to be worked out at each request")
	}
	return &formula{src: src, each: p.each, root: root, controls: p.controls, measures: p.measures > 0, ticks: p.ticks, said: p.said.of(m)}, nil
}

type formulaToken struct {
	text   string
	column int
}

func (t formulaToken) unexpected() error {
	if t.text == "" {
		return errors.New("the formula stops before its end")
	}
	return fmt.Errorf("%q is not expected at character %d of the formula", t.text, t.column)
}

func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func lexFormula(src string) ([]formulaToken, error) {
	var out []formulaToken
	for i := 0; i < len(src); {
		c, end := src[i], i+1
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
			continue
		case c == '{':
			for end < len(src) && src[end-1] != '}' {
				end++
			}
		case isNameByte(c) || c == '.':
			for end < len(src) && (isNameByte(src[end]) || src[end] == '.') {
				end++
			}
		case strings.IndexByte("+-*/(),<>", c) < 0:
			return nil, fmt.Errorf("%q is not expected at character %d of the formula", src[i:end], i+1)
		}
		out = append(out, formulaToken{src[i:end], i + 1})
		i = end
	}
	return out, nil
}

// rateFormula reads what a counter counts by: a rate is worked out when something is
// set, and one that changed with the time alone would not be what was counted.
func (m *liveModel) rateFormula(src string, each int) (*formula, error) {
	f, err := m.parseFormula(src, each)
	if err == nil && f.ticks {
		return nil, errors.New("what a counter counts by does not follow the time: no since")
	}
	return f, err
}

type formulaParser struct {
	m    *liveModel
	toks []formulaToken
	i    int
	each int
	// several says that an operand of max, min, sum or mean is being read, loop
	// the parameter it goes over once a name in it says so, and inner that a
	// function inside it already does.
	several bool
	loop    int
	inner   bool
	depth   int

	controls map[int]bool
	// measures counts the levels read other than against a limit; compared is
	// how many functions that only compare are around.
	measures, compared int
	ticks              bool
	work               int
	// plain is a formula that nothing is remembered for.
	plain bool
	// of is the level it says where to go, whose first value it may name: startWord.
	of   *control
	said formulaParts
}

type formulaParts []formulaPart

func (p *formulaParts) add(parts ...formulaPart) {
	for _, x := range parts {
		if !slices.Contains(*p, x) {
			*p = append(*p, x)
		}
	}
}

// of leaves out what one of the others is itself made of: "Supplied by" says what the
// mains does to a battery, and the mains beside it would say it twice.
func (p formulaParts) of(m *liveModel) []formulaPart {
	return slices.DeleteFunc(slices.Clone(p), func(x formulaPart) bool {
		return !x.computed && slices.ContainsFunc(p, func(y formulaPart) bool { return y.computed && m.computed[y.index].formula.controls[x.index] })
	})
}

// startWord is what a level starts at, in the formula of what it follows: the ports of a
// switch go up and down together, and each is still the port it is.
const startWord = "start"

// startNode is where the row's level starts.
type startNode struct{ of *control }

func (n startNode) eval(_ *liveView, row int) float64 { return n.of.start(max(row, 1)) }

func (p *formulaParser) peek() formulaToken {
	if p.i < len(p.toks) {
		return p.toks[p.i]
	}
	return formulaToken{}
}

func (p *formulaParser) next() formulaToken {
	t := p.peek()
	p.i++
	return t
}

func (p *formulaParser) take(s string) error {
	if t := p.next(); t.text != s {
		return t.unexpected()
	}
	return nil
}

// sum reads a sum, or two of them and the > or the < between.
func (p *formulaParser) sum() (expr, error) {
	before := p.measures
	a, err := p.terms()
	if err != nil {
		return nil, err
	}
	name, ok := map[string]string{">": "over", "<": "under"}[p.peek().text]
	if !ok {
		return a, nil
	}
	p.next()
	p.measures = before
	p.compared++
	b, err := p.terms()
	p.compared--
	return callNode{name: name, args: []expr{a, b}}, err
}

func (p *formulaParser) terms() (expr, error)   { return p.chain("+-", p.product) }
func (p *formulaParser) product() (expr, error) { return p.chain("*/", p.factor) }

func (p *formulaParser) chain(ops string, of func() (expr, error)) (expr, error) {
	a, err := of()
	for err == nil {
		t := p.peek()
		if t.text == "" || !strings.Contains(ops, t.text) {
			return a, nil
		}
		p.next()
		var b expr
		if b, err = of(); err == nil {
			a = signNode{op: t.text[0], a: a, b: b}
		}
	}
	return nil, err
}

func (p *formulaParser) factor() (expr, error) {
	if p.depth++; p.depth > maxFormulaDepth {
		return nil, fmt.Errorf("the formula has more than %d brackets in one another", maxFormulaDepth)
	}
	defer func() { p.depth-- }()
	p.work++
	t := p.next()
	switch {
	case t.text == "":
		return nil, t.unexpected()
	case t.text == "-":
		n, err := p.factor()
		return signNode{op: '-', a: numberNode(0), b: n}, err
	case t.text == "(":
		n, err := p.sum()
		if err != nil {
			return nil, err
		}
		return n, p.take(")")
	case t.text[0] == '{':
		return p.braces(t)
	case t.text[0] >= '0' && t.text[0] <= '9' || t.text[0] == '.':
		v, err := strconv.ParseFloat(t.text, 64)
		if err != nil || math.IsInf(v, 0) {
			return nil, fmt.Errorf("%q is not a number", t.text)
		}
		return numberNode(v), nil
	case !isNameByte(t.text[0]):
		return nil, t.unexpected()
	}
	if p.peek().text == "(" {
		return p.call(t)
	}
	return p.name(t)
}

// braces reads the row, its place in its group or its group.
func (p *formulaParser) braces(t formulaToken) (expr, error) {
	if t.text == instancePlaceholder {
		if p.each < 0 && !p.several {
			return nil, errors.New(`"{#}" is the row, and there is one value`)
		}
		return rowNode{}, nil
	}
	if p.each < 0 || p.several {
		return nil, fmt.Errorf("%s: the formula is worked out for no row there", t.text)
	}
	sum, err := p.m.readBraces(t.text, p.each)
	if err != nil {
		return nil, err
	}
	if len(sum) != 1 || sum[0].times != 1 || sum[0].of != 'p' && sum[0].of != 'g' {
		return nil, fmt.Errorf("%s: a formula adds and multiplies outside of the braces", t.text)
	}
	return placeNode{each: p.each, group: sum[0].of == 'g'}, nil
}

// name reads a control, a computed value or a parameter, and which row of it.
func (p *formulaParser) name(t formulaToken) (expr, error) {
	id, at, fixed := strings.Cut(t.text, ".")
	sym, ok := p.m.symbols[id]
	if t.text == startWord && p.of != nil {
		return startNode{p.of}, nil
	}
	if !ok {
		return nil, fmt.Errorf("the formula names %q, which is no parameter, control or computed value before it", id)
	}
	n := refNode{sym: sym}
	switch {
	case fixed:
		k, err := strconv.Atoi(at)
		if err != nil || k < 1 || sym.each < 0 {
			return nil, fmt.Errorf("%q names no row", t.text)
		}
		if fewest := p.m.rows[sym.each].fewest; k > fewest {
			return nil, fmt.Errorf("%q: a device may have as few as %d", t.text, fewest)
		}
		n.at = k
	case sym.each < 0:
	case p.several && p.loop >= 0 && p.m.rows[p.loop].per == sym.each:
		n.up = p.loop + 1
	case p.several:
		if p.loop >= 0 && p.loop != sym.each {
			return nil, fmt.Errorf("%q: there are not as many %s as %s", t.text, p.m.params[sym.each].Name, p.m.params[p.loop].Name)
		}
		p.loop = sym.each
	case p.each >= 0 && p.m.rows[p.each].per == sym.each:
		n.up = p.each + 1
	case p.each != sym.each:
		return nil, fmt.Errorf("there are several of %q: write max(%s), %s.1, or give this one \"each\": %q", id, id, id, p.m.params[sym.each].Name)
	}
	switch sym.kind {
	case symControl:
		p.controls[sym.index] = true
		p.said.add(formulaPart{index: sym.index})
		if p.m.controls[sym.index].level != nil && p.compared == 0 {
			p.measures++
		}
	case symComputed:
		f := p.m.computed[sym.index].formula
		if p.m.computed[sym.index].name != "" {
			p.said.add(formulaPart{computed: true, index: sym.index})
		} else {
			p.said.add(f.said...)
		}
		for c := range f.controls {
			p.controls[c] = true
		}
		if f.measures && p.compared == 0 {
			p.measures++
		}
		p.ticks = p.ticks || f.ticks
	}
	return n, nil
}

func (p *formulaParser) call(name formulaToken) (expr, error) {
	want, ok := formulaFunctions[name.text]
	if !ok {
		names := make([]string, 0, len(formulaFunctions))
		for n := range formulaFunctions {
			names = append(names, n)
		}
		slices.Sort(names)
		return nil, fmt.Errorf("there is no function %q: %s", name.text, strings.Join(names, ", "))
	}
	p.next() // the bracket
	if want < 0 {
		return p.callSeveral(name.text)
	}
	if name.text == "is" || name.text == "since" {
		return p.callState(name.text)
	}
	n := callNode{name: name.text}
	for i := range want {
		if i > 0 {
			if err := p.take(","); err != nil {
				return nil, fmt.Errorf("%s takes %d operands: %w", name.text, want, err)
			}
		}
		comparing := name.text == "over" || name.text == "under" || name.text == "if" && i == 0
		if comparing {
			p.compared++
		}
		a, err := p.sum()
		if comparing {
			p.compared--
		}
		if err != nil {
			return nil, err
		}
		n.args = append(n.args, a)
	}
	if (name.text == "over" || name.text == "under") && p.peek().text == "," {
		return p.latch(n)
	}
	if name.text == "draw" {
		p.m.draws++
		return drawNode{n: p.m.draws, lo: n.args[0], hi: n.args[1]}, p.take(")")
	}
	return n, p.take(")")
}

// latch reads the third operand of an over or an under.
func (p *formulaParser) latch(of callNode) (expr, error) {
	p.next() // the comma
	if p.plain {
		return nil, fmt.Errorf("%s takes 2 operands here: \"lasting\" says for how long", of.name)
	}
	p.compared++
	back, err := p.sum()
	p.compared--
	if err != nil {
		return nil, err
	}
	n := latchNode{n: len(p.m.latches), under: of.name == "under", x: of.args[0], limit: of.args[1], back: back}
	each := p.each
	if p.several {
		each = p.loop
	}
	p.m.latches = append(p.m.latches, latch{n, each})
	return n, p.take(")")
}

func (p *formulaParser) callSeveral(name string) (expr, error) {
	n := severalNode{name: name}
	outer := *p
	loops := false
	for {
		p.several, p.loop, p.inner = true, -1, false
		before := p.work
		a, err := p.sum()
		if err != nil {
			return nil, err
		}
		if p.loop >= 0 && p.inner {
			return nil, fmt.Errorf("one %s over every row inside another: give the inner one a name in \"computed\"", name)
		}
		if p.loop >= 0 {
			p.work = before + (p.work-before)*max(p.m.rows[p.loop].most, 1)
		}
		loops = loops || p.loop >= 0 || p.inner
		n.args, n.loops = append(n.args, a), append(n.loops, p.loop)
		n.own = append(n.own, p.loop >= 0 && p.each >= 0 && p.m.rows[p.loop].per == p.each)
		if p.peek().text != "," {
			break
		}
		p.next()
	}
	p.several, p.loop, p.inner = outer.several, outer.loop, outer.inner || loops
	return n, p.take(")")
}

// callState reads is(control, state) and since(control, state).
func (p *formulaParser) callState(name string) (expr, error) {
	t := p.next()
	if t.text == "" || !isNameByte(t.text[0]) {
		return nil, t.unexpected()
	}
	p.compared++
	a, err := p.name(t)
	p.compared--
	if err != nil {
		return nil, err
	}
	if err := p.take(","); err != nil {
		return nil, err
	}
	ref, _ := a.(refNode)
	var states []State
	switch ref.sym.kind {
	case symControl:
		states = p.m.controls[ref.sym.index].states
	case symComputed:
		states = p.m.computed[ref.sym.index].states
	}
	want := p.next()
	i := slices.IndexFunc(states, func(s State) bool { return s.Name == want.text })
	if i < 0 {
		return nil, fmt.Errorf("%q is no state of %s", want.text, t.text)
	}
	if name == "is" {
		return callNode{name: name, args: []expr{a, numberNode(states[i].Value)}}, p.take(")")
	}
	if ref.sym.kind != symControl {
		return nil, fmt.Errorf("since is about a control, and %s is worked out", t.text)
	}
	p.ticks = true
	if p.compared == 0 {
		p.measures++
	}
	return sinceNode{of: ref, state: float64(states[i].Value)}, p.take(")")
}
