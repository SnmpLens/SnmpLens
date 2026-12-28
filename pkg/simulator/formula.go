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
// signs, brackets, names of the same file and eight functions: no loop, no text,
// nothing that does not end.
//
// A control there are several of, one a fan, stands for the row's own; inside
// max, min, sum and mean it stands for all of them.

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
var formulaFunctions = map[string]int{"max": -1, "min": -1, "sum": -1, "mean": -1, "over": 2, "under": 2, "is": 2, "if": 3, "round": 1}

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
	// controls are those it depends on, through computed values included.
	controls map[int]bool
	// measures says that it follows a level closely, where another only says
	// which side of a limit it is on.
	measures bool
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

type rowNode struct{}

func (rowNode) eval(_ *liveView, row int) float64 { return float64(row) }

// refNode is a name: at is the row it says (psu.2), or 0 for the row's own.
type refNode struct {
	sym symbol
	at  int
}

func (n refNode) eval(v *liveView, row int) float64 {
	switch {
	case n.sym.kind == symParameter:
		return float64(v.st.of.counts[n.sym.index])
	case n.sym.each < 0:
		row = 1
	case n.at > 0:
		row = n.at
	}
	if n.sym.kind == symControl {
		return v.control(n.sym.index, row)
	}
	return v.computed(n.sym.index, row)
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
// parameter it is worked out for every row of, or -1.
type severalNode struct {
	name  string
	args  []expr
	loops []int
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
		for r := 1; r <= v.st.of.counts[n.loops[i]]; r++ {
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
	p := formulaParser{m: m, toks: toks, each: each, loop: -1, controls: map[int]bool{}}
	root, err := p.sum()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.text != "" {
		return nil, t.unexpected()
	}
	if m.work += p.work * max(m.most(each), 1); m.work > maxFormulaWork {
		return nil, errors.New("the model's formulas go over too many rows to be worked out at each request")
	}
	return &formula{src: src, root: root, controls: p.controls, measures: p.measures > 0}, nil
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
		case strings.HasPrefix(src[i:], instancePlaceholder):
			end = i + len(instancePlaceholder)
		case isNameByte(c) || c == '.':
			for end < len(src) && (isNameByte(src[end]) || src[end] == '.') {
				end++
			}
		case strings.IndexByte("+-*/(),", c) < 0:
			return nil, fmt.Errorf("%q is not expected at character %d of the formula", src[i:end], i+1)
		}
		out = append(out, formulaToken{src[i:end], i + 1})
		i = end
	}
	return out, nil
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
	work               int
}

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

func (p *formulaParser) sum() (expr, error)     { return p.chain("+-", p.product) }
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
	case t.text == instancePlaceholder:
		if p.each < 0 && !p.several {
			return nil, errors.New(`"{#}" is the row, and there is one value`)
		}
		return rowNode{}, nil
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

// name reads a control, a computed value or a parameter, and which row of it.
func (p *formulaParser) name(t formulaToken) (expr, error) {
	id, at, fixed := strings.Cut(t.text, ".")
	sym, ok := p.m.symbols[id]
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
		if fewest := p.m.params[sym.each].Min; k > fewest {
			return nil, fmt.Errorf("%q: a device may have as few as %d", t.text, fewest)
		}
		n.at = k
	case sym.each < 0:
	case p.several:
		if p.loop >= 0 && p.loop != sym.each {
			return nil, fmt.Errorf("%q: there are not as many %s as %s", t.text, p.m.params[sym.each].Name, p.m.params[p.loop].Name)
		}
		p.loop = sym.each
	case p.each != sym.each:
		return nil, fmt.Errorf("there are several of %q: write max(%s), %s.1, or give this one \"each\": %q", id, id, id, p.m.params[sym.each].Name)
	}
	switch sym.kind {
	case symControl:
		p.controls[sym.index] = true
		if p.m.controls[sym.index].level != nil && p.compared == 0 {
			p.measures++
		}
	case symComputed:
		f := p.m.computed[sym.index].formula
		for c := range f.controls {
			p.controls[c] = true
		}
		if f.measures && p.compared == 0 {
			p.measures++
		}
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
	if name.text == "is" {
		return p.callIs()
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
			p.work = before + (p.work-before)*max(p.m.params[p.loop].Max, 1)
		}
		loops = loops || p.loop >= 0 || p.inner
		n.args, n.loops = append(n.args, a), append(n.loops, p.loop)
		if p.peek().text != "," {
			break
		}
		p.next()
	}
	p.several, p.loop, p.inner = outer.several, outer.loop, outer.inner || loops
	return n, p.take(")")
}

// callIs reads is(control, state).
func (p *formulaParser) callIs() (expr, error) {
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
	return callNode{name: "is", args: []expr{a, numberNode(states[i].Value)}}, p.take(")")
}
