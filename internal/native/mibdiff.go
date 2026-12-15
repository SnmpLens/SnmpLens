package native

import "strings"

// A line diff, for comparing a MIB with the copy that ships in SnmpLens or
// with one of its backups: mibeditor/diff.js, ported and held to its cases.
// Myers's algorithm, what the two texts share at either end set aside first,
// and two texts too different past diffMaxEdits said to be so rather than
// compared at any cost.

const (
	diffMaxEdits = 2000
	// diffContext is how many lines are kept round each change.
	diffContext = 3
)

// lineRow is a line kept, removed or added, numbered in the text it is in
// (0 for the other), or, in what hunks returns, a run left out.
type lineRow struct {
	kind string // "same", "del", "add" or "skip"
	a, b int
	text string
	// count is how many lines a skip holds.
	count int
}

type lineDiff struct {
	rows           []lineRow
	added, removed int
	tooDifferent   bool
}

func diffLines(before, after string, maxEdits int) lineDiff {
	a, b := diffSplit(before), diffSplit(after)
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	endA, endB := len(a), len(b)
	for endA > start && endB > start && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	ops, ok := myers(a[start:endA], b[start:endB], maxEdits)
	if !ok {
		return lineDiff{tooDifferent: true}
	}
	var d lineDiff
	for i := 0; i < start; i++ {
		d.rows = append(d.rows, lineRow{kind: "same", a: i + 1, b: i + 1, text: a[i]})
	}
	for _, op := range ops {
		switch op.op {
		case '=':
			d.rows = append(d.rows, lineRow{kind: "same", a: start + op.x + 1, b: start + op.y + 1, text: a[start+op.x]})
		case '-':
			d.removed++
			d.rows = append(d.rows, lineRow{kind: "del", a: start + op.x + 1, text: a[start+op.x]})
		default:
			d.added++
			d.rows = append(d.rows, lineRow{kind: "add", b: start + op.y + 1, text: b[start+op.y]})
		}
	}
	for i := 0; endA+i < len(a); i++ {
		d.rows = append(d.rows, lineRow{kind: "same", a: endA + i + 1, b: endB + i + 1, text: a[endA+i]})
	}
	return d
}

// hunks is hunks: every change with context lines either side, and in place
// of each run left out one row saying how many lines it holds.
func hunks(rows []lineRow, context int) []lineRow {
	keep := make([]bool, len(rows))
	for i, r := range rows {
		if r.kind == "same" {
			continue
		}
		for j := max(0, i-context); j <= min(len(rows)-1, i+context); j++ {
			keep[j] = true
		}
	}
	var out []lineRow
	skipped := 0
	for i, r := range rows {
		if !keep[i] {
			skipped++
			continue
		}
		if skipped > 0 {
			out = append(out, lineRow{kind: "skip", count: skipped})
		}
		skipped = 0
		out = append(out, r)
	}
	if skipped > 0 && len(out) > 0 {
		out = append(out, lineRow{kind: "skip", count: skipped})
	}
	return out
}

func diffSplit(text string) []string {
	s := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	// A final newline ends the last line; it does not start another.
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

type editOp struct {
	op   byte // '=', '-' or '+'
	x, y int
}

func myers(a, b []string, maxEdits int) ([]editOp, bool) {
	n, m := len(a), len(b)
	most := n + m
	if most == 0 {
		return nil, true
	}
	off := most + 1
	v := make([]int, 2*most+3)
	// v as it stood at the start of each round, k from -d-1 to d+1.
	var trace [][]int
	for d := 0; d <= most; d++ {
		if d > maxEdits {
			return nil, false
		}
		trace = append(trace, append([]int(nil), v[off-d-1:off+d+2]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				return backtrack(trace, n, m, d), true
			}
		}
	}
	return nil, false
}

func backtrack(trace [][]int, n, m, last int) []editOp {
	var ops []editOp
	x, y := n, m
	for d := last; d > 0; d-- {
		snap := trace[d]
		at := func(k int) int { return snap[k+d+1] }
		k := x - y
		prevK := k - 1
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			prevK = k + 1
		}
		prevX := at(prevK)
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			ops = append(ops, editOp{'=', x - 1, y - 1})
			x--
			y--
		}
		if x == prevX {
			ops = append(ops, editOp{'+', x, y - 1})
		} else {
			ops = append(ops, editOp{'-', x - 1, y})
		}
		x, y = prevX, prevY
	}
	for x > 0 && y > 0 {
		ops = append(ops, editOp{'=', x - 1, y - 1})
		x--
		y--
	}
	for i, j := 0, len(ops)-1; i < j; i, j = i+1, j-1 {
		ops[i], ops[j] = ops[j], ops[i]
	}
	return ops
}
