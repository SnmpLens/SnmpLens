package i18n

import (
	"fmt"
	"strings"
)

// The messages are the webview's (frontend/src/i18n/*.json), written for
// svelte-i18n, which reads them as ICU MessageFormat through intl-messageformat.
// What the five locales use of it, and so what this reads: text; {name}; {name,
// number}; {name, plural, =N {…} one {…} other {…}} with # for the number; and
// the apostrophe, which quotes a brace ('{') and doubles itself ('') and is
// otherwise an apostrophe, as intl-messageformat reads it. Anything else is a
// message this cannot read, and every message of every locale is read by a test.

// node is a piece of a parsed message.
type node struct {
	text string // literal text, when arg is ""
	arg  string // the value named
	kind string // "", "number" or "plural"
	// cases are a plural's, by selector: "=0", "one", "other".
	cases map[string][]node
	// hash is a # inside a plural case: the plural's number.
	hash bool
}

// parse reads a message.
func parse(msg string) ([]node, error) {
	p := parser{s: msg}
	nodes, err := p.nodes(false)
	if err != nil {
		return nil, err
	}
	if p.i < len(p.s) {
		return nil, fmt.Errorf("unexpected %q at %d", p.s[p.i], p.i)
	}
	return nodes, nil
}

type parser struct {
	s string
	i int
}

// nodes reads until the end, or a closing brace when inner.
func (p *parser) nodes(inner bool) ([]node, error) {
	var out []node
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, node{text: text.String()})
			text.Reset()
		}
	}
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '\'':
			// '' is an apostrophe; '{ or '} opens a quote that runs to the
			// next lone apostrophe; any other apostrophe is itself.
			if p.i+1 < len(p.s) && p.s[p.i+1] == '\'' {
				text.WriteByte('\'')
				p.i += 2
				continue
			}
			if p.i+1 < len(p.s) && (p.s[p.i+1] == '{' || p.s[p.i+1] == '}' || (inner && p.s[p.i+1] == '#')) {
				p.i++
				for p.i < len(p.s) {
					if p.s[p.i] == '\'' {
						if p.i+1 < len(p.s) && p.s[p.i+1] == '\'' {
							text.WriteByte('\'')
							p.i += 2
							continue
						}
						p.i++
						break
					}
					text.WriteByte(p.s[p.i])
					p.i++
				}
				continue
			}
			text.WriteByte(c)
			p.i++
		case c == '{':
			flush()
			n, err := p.argument()
			if err != nil {
				return nil, err
			}
			out = append(out, n)
		case c == '}':
			if !inner {
				return nil, fmt.Errorf("unmatched } at %d", p.i)
			}
			flush()
			return out, nil
		case c == '#' && inner:
			flush()
			out = append(out, node{hash: true})
			p.i++
		default:
			text.WriteByte(c)
			p.i++
		}
	}
	if inner {
		return nil, fmt.Errorf("unclosed {")
	}
	flush()
	return out, nil
}

// argument reads {name}, {name, number} or {name, plural, …}, from its brace.
func (p *parser) argument() (node, error) {
	p.i++ // {
	name := p.word()
	if name == "" {
		return node{}, fmt.Errorf("an argument without a name at %d", p.i)
	}
	p.space()
	if p.peek() == '}' {
		p.i++
		return node{arg: name}, nil
	}
	if p.peek() != ',' {
		return node{}, fmt.Errorf("expected , or } after %s", name)
	}
	p.i++
	p.space()
	kind := p.word()
	p.space()
	switch kind {
	case "number":
		if p.peek() != '}' {
			return node{}, fmt.Errorf("a number format with a style, after %s", name)
		}
		p.i++
		return node{arg: name, kind: "number"}, nil
	case "plural":
		if p.peek() != ',' {
			return node{}, fmt.Errorf("expected , after plural")
		}
		p.i++
		n := node{arg: name, kind: "plural", cases: map[string][]node{}}
		for {
			p.space()
			if p.peek() == '}' {
				p.i++
				break
			}
			sel := p.selector()
			if sel == "" {
				return node{}, fmt.Errorf("a plural case without a selector in %s", name)
			}
			p.space()
			if p.peek() != '{' {
				return node{}, fmt.Errorf("expected { after %s", sel)
			}
			p.i++
			body, err := p.nodes(true)
			if err != nil {
				return node{}, err
			}
			p.i++ // }
			n.cases[sel] = body
		}
		if _, ok := n.cases["other"]; !ok {
			return node{}, fmt.Errorf("a plural without other, in %s", name)
		}
		return n, nil
	}
	return node{}, fmt.Errorf("an argument of kind %q", kind)
}

func (p *parser) peek() byte {
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

func (p *parser) space() {
	for p.i < len(p.s) && strings.IndexByte(" \t\n\r", p.s[p.i]) >= 0 {
		p.i++
	}
}

func (p *parser) word() string {
	start := p.i
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '_' || c == '.' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			p.i++
			continue
		}
		break
	}
	return p.s[start:p.i]
}

func (p *parser) selector() string {
	if p.peek() == '=' {
		p.i++
		return "=" + p.word()
	}
	return p.word()
}
