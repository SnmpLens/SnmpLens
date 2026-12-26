package mib

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/gosnmp/gomib/syntax"
)

// The editor's reading of a MIB, from gomib's syntax package.
//
// gomib parses into a lossless concrete syntax tree: tokens that are byte
// spans and nothing more, their text read back from the source. What the
// editor checks — the outline, the semantic analysis, the imports, the dates a
// module states — reads the few things below, converted ONCE here: names as
// text, positions as a line and a column in characters, which is the unit of
// every position this package reports. Nothing else in the package knows the
// shape of gomib's tree, so a change to it is a change to this file, and
// syntaxcontract_test.go fails at the upgrade that makes one.

// srcPos is a 1-based line and a 1-based column counted in characters.
type srcPos struct{ Line, Column int }

// smiModule is the first module of a file: the one its DEFINITIONS line names.
type smiModule struct {
	Name string
	// End is the byte offset just past the module's END: a file holding a
	// second module is read up to there, since its imports are its own.
	End      int
	Imports  []smiImport
	Identity *smiIdentity
	Types    []smiType
	Nodes    []smiNode
	Macros   []smiMacro
	// Order is every definition in the order the file defines it, for the
	// outline: identity, types, nodes and macros by their kind and index.
	Order []smiRefTo
}

// smiRefTo names one definition of a module by its list and its place in it.
type smiRefTo struct {
	List  byte // 'i' identity, 't' type, 'n' node, 'm' macro
	Index int
}

// smiImport is one `a, b FROM M` group, placed at its first name.
type smiImport struct {
	Pos    srcPos
	Names  []string
	Module string
}

// smiIdentity is the MODULE-IDENTITY.
type smiIdentity struct {
	Name        string
	Pos         srcPos
	Description string
	// Dates are LAST-UPDATED, then every REVISION, as written, and DateAt the
	// byte offset of each one's opening quote.
	Dates  []string
	DateAt []int
}

// smiSyntax is a SYNTAX clause as a reader names it.
type smiSyntax struct {
	Pos srcPos
	// Name is the type named: a type of the module or of another, a base type,
	// "OCTET STRING", "OBJECT IDENTIFIER", "INTEGER" or "BITS". Empty for a
	// table, whose type is the row it is a SEQUENCE OF.
	Name string
	// Enum: the type lists named numbers or named bits.
	Enum bool
	// SequenceOf is the row type of a table.
	SequenceOf string
}

// smiType is a type the module defines: a TEXTUAL-CONVENTION or an
// assignment.
type smiType struct {
	Name string
	Pos  srcPos
	// Syntax is what the type is defined as: a TEXTUAL-CONVENTION's SYNTAX or
	// the type assigned. Nil for a SEQUENCE, a CHOICE and a tagged type.
	Syntax *smiSyntax
	TC     bool
	// Construct is SEQUENCE for a SEQUENCE { … }, a table's row, and CHOICE
	// for a CHOICE { … }, which only the SMI's own modules define.
	Construct           string
	Status, Description string
}

// Node kinds.
const (
	smiValue             = "value" // OBJECT IDENTIFIER ::= { … }
	smiObjectType        = "object-type"
	smiObjectIdentity    = "object-identity"
	smiNotificationType  = "notification-type"
	smiObjectGroup       = "object-group"
	smiNotificationGroup = "notification-group"
	smiModuleCompliance  = "module-compliance"
	smiAgentCapabilities = "agent-capabilities"
	smiTrapType          = "trap-type"
)

// smiNode is a definition that has an OID, or a TRAP-TYPE's number.
type smiNode struct {
	Name string
	Pos  srcPos
	Kind string
	// Clauses is where an OBJECT-TYPE's clauses start, its SYNTAX: what is
	// said of the object as a whole is said there.
	Clauses srcPos
	Syntax  *smiSyntax
	Access  string
	Status  string
	// Description is the text of the DESCRIPTION, without its quotes, and
	// HasDescription whether there is one at all.
	Description    string
	HasDescription bool
	Index          []smiName
	Augments       *smiName
	Oid            *smiOid
	// TrapNumber is a TRAP-TYPE's `::= n`.
	TrapNumber string
}

// smiName is a name somewhere in a clause, where it is written.
type smiName struct {
	Name string
	Pos  srcPos
}

// smiOid is `{ parent n … }`, placed at its first component.
type smiOid struct {
	Pos  srcPos
	Subs []smiSub
}

// smiSub is one component: a name, a number, or both as in `iso(1)`.
type smiSub struct {
	Name, Number string
}

// smiMacro is a MACRO the module defines.
type smiMacro struct {
	Name string
	Pos  srcPos
}

// lineIndex turns byte offsets into lines and character columns, the column counted on from
// the last one asked for when it is further on the same line: a file may be one line, and what
// asks goes through it in order.
type lineIndex struct {
	text   string
	starts []int
	last   int // the offset last asked for, at a column of its line
	column int
}

func newLineIndex(text string) *lineIndex {
	starts := []int{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return &lineIndex{text: text, starts: starts, column: 1}
}

func (x *lineIndex) at(offset int) srcPos {
	offset = min(max(offset, 0), len(x.text))
	line := sort.Search(len(x.starts), func(i int) bool { return x.starts[i] > offset })
	from, column := x.starts[line-1], 1
	if x.last >= from && x.last <= offset {
		from, column = x.last, x.column
	}
	x.last, x.column = offset, column+utf8.RuneCountInString(x.text[from:offset])
	return srcPos{Line: line, Column: x.column}
}

// smiReader reads tokens back from the text they were parsed from.
type smiReader struct {
	text  string
	lines *lineIndex
}

func (r *smiReader) span(t syntax.SyntaxToken) (int, int, bool) {
	if t.IsZero() {
		return 0, 0, false
	}
	s, e := int(t.Span.Start), int(t.Span.End)
	if s > e || e > len(r.text) {
		return 0, 0, false
	}
	return s, e, true
}

func (r *smiReader) str(t syntax.SyntaxToken) string {
	s, e, ok := r.span(t)
	if !ok {
		return ""
	}
	return r.text[s:e]
}

func (r *smiReader) pos(t syntax.SyntaxToken) srcPos {
	s, _, ok := r.span(t)
	if !ok {
		return srcPos{}
	}
	return r.lines.at(s)
}

// quoted is a quoted string's text without its quotes.
func (r *smiReader) quoted(t syntax.SyntaxToken) string {
	s := r.str(t)
	s = strings.TrimPrefix(s, `"`)
	return strings.TrimSuffix(s, `"`)
}

func (r *smiReader) description(c *syntax.DescriptionClauseNode) (string, bool) {
	if c == nil {
		return "", false
	}
	return r.quoted(c.Value), true
}

func (r *smiReader) status(c *syntax.StatusClauseNode) string {
	if c == nil {
		return ""
	}
	return r.str(c.Value)
}

func (r *smiReader) oid(o *syntax.OidValueNode) *smiOid {
	if o == nil {
		return nil
	}
	out := &smiOid{Pos: r.pos(o.LBrace)}
	if len(o.Components) > 0 {
		out.Pos = r.lines.at(int(o.Components[0].Span.Start))
	}
	for _, c := range o.Components {
		out.Subs = append(out.Subs, smiSub{Name: r.str(c.Name), Number: r.str(c.Number)})
	}
	return out
}

// syntaxOf names a SYNTAX: the type it refers to, with what a reader needs to
// tell a table and an enumeration apart.
func (r *smiReader) syntaxOf(n syntax.TypeSyntaxNode) *smiSyntax {
	switch s := n.(type) {
	case *syntax.TypeRefSyntaxNode:
		return &smiSyntax{Name: r.str(s.Name), Pos: r.pos(s.Name)}
	case *syntax.IntegerEnumSyntaxNode:
		return &smiSyntax{Name: r.str(s.Base), Pos: r.pos(s.Base), Enum: true}
	case *syntax.BitsSyntaxNode:
		return &smiSyntax{Name: "BITS", Pos: r.pos(s.Keyword), Enum: true}
	case *syntax.ConstrainedSyntaxNode:
		return r.syntaxOf(s.Base)
	case *syntax.SequenceOfSyntaxNode:
		return &smiSyntax{SequenceOf: r.str(s.Entry), Pos: r.pos(s.Entry)}
	case *syntax.OctetStringSyntaxNode:
		return &smiSyntax{Name: "OCTET STRING", Pos: r.pos(s.Octet)}
	case *syntax.ObjectIdentifierSyntaxNode:
		return &smiSyntax{Name: "OBJECT IDENTIFIER", Pos: r.pos(s.Object)}
	}
	return nil
}

func (r *smiReader) clauseSyntax(c *syntax.SyntaxClauseNode) *smiSyntax {
	if c == nil {
		return nil
	}
	return r.syntaxOf(c.Syntax)
}

// readModule reads the first module of a parse. Nil when there is none.
func readModule(text string, file *syntax.ModuleFile) *smiModule {
	if file == nil || len(file.Modules) == 0 {
		return nil
	}
	r := &smiReader{text: text, lines: newLineIndex(text)}
	m := &file.Modules[0]
	out := &smiModule{Name: r.str(m.Name), End: min(int(m.Span.End), len(text))}

	if m.Imports != nil {
		for _, g := range m.Imports.Groups {
			imp := smiImport{Module: r.str(g.Module), Pos: r.pos(g.From)}
			if len(g.Symbols) > 0 {
				imp.Pos = r.pos(g.Symbols[0])
			}
			for _, s := range g.Symbols {
				imp.Names = append(imp.Names, r.str(s))
			}
			out.Imports = append(out.Imports, imp)
		}
	}

	node := func(n smiNode) {
		out.Order = append(out.Order, smiRefTo{'n', len(out.Nodes)})
		out.Nodes = append(out.Nodes, n)
	}
	for _, def := range m.Body {
		switch d := def.(type) {
		case *syntax.ModuleIdentityNode:
			if out.Identity != nil {
				continue // a second one is gomib's to report; the first is the module's
			}
			id := &smiIdentity{Name: r.str(d.Name), Pos: r.pos(d.Name)}
			id.Description, _ = r.description(d.Description)
			date := func(t syntax.SyntaxToken) {
				if at, _, ok := r.span(t); ok {
					id.Dates = append(id.Dates, r.quoted(t))
					id.DateAt = append(id.DateAt, at)
				}
			}
			if d.LastUpdated != nil {
				date(d.LastUpdated.Value)
			}
			for _, rev := range d.Revisions {
				date(rev.Date)
			}
			out.Identity = id
			out.Order = append(out.Order, smiRefTo{'i', 0})

		case *syntax.ObjectTypeNode:
			n := smiNode{Name: r.str(d.Name), Pos: r.pos(d.Name), Kind: smiObjectType,
				Clauses: r.pos(d.Keyword), Syntax: r.clauseSyntax(d.Syntax),
				Status: r.status(d.Status), Oid: r.oid(d.Oid)}
			if d.Syntax != nil {
				n.Clauses = r.pos(d.Syntax.Keyword)
			}
			if d.Access != nil {
				n.Access = r.str(d.Access.Value)
			}
			n.Description, n.HasDescription = r.description(d.Description)
			if d.Index != nil {
				for _, it := range d.Index.Items {
					name := r.str(it.Object)
					if !it.StringKeyword.IsZero() {
						name = "OCTET STRING"
					}
					n.Index = append(n.Index, smiName{Name: name, Pos: r.pos(it.Object)})
				}
			}
			if d.Augments != nil {
				n.Augments = &smiName{Name: r.str(d.Augments.Target), Pos: r.pos(d.Augments.Target)}
			}
			node(n)

		case *syntax.ObjectIdentityNode:
			n := smiNode{Name: r.str(d.Name), Pos: r.pos(d.Name), Kind: smiObjectIdentity, Status: r.status(d.Status), Oid: r.oid(d.Oid)}
			n.Description, n.HasDescription = r.description(d.Description)
			node(n)
		case *syntax.NotificationTypeNode:
			n := smiNode{Name: r.str(d.Name), Pos: r.pos(d.Name), Kind: smiNotificationType, Status: r.status(d.Status), Oid: r.oid(d.Oid)}
			n.Description, n.HasDescription = r.description(d.Description)
			node(n)
		case *syntax.ObjectGroupNode:
			n := smiNode{Name: r.str(d.Name), Pos: r.pos(d.Name), Kind: smiObjectGroup, Status: r.status(d.Status), Oid: r.oid(d.Oid)}
			n.Description, n.HasDescription = r.description(d.Description)
			node(n)
		case *syntax.NotificationGroupNode:
			n := smiNode{Name: r.str(d.Name), Pos: r.pos(d.Name), Kind: smiNotificationGroup, Status: r.status(d.Status), Oid: r.oid(d.Oid)}
			n.Description, n.HasDescription = r.description(d.Description)
			node(n)
		case *syntax.ModuleComplianceNode:
			n := smiNode{Name: r.str(d.Name), Pos: r.pos(d.Name), Kind: smiModuleCompliance, Status: r.status(d.Status), Oid: r.oid(d.Oid)}
			n.Description, n.HasDescription = r.description(d.Description)
			node(n)
		case *syntax.AgentCapabilitiesNode:
			n := smiNode{Name: r.str(d.Name), Pos: r.pos(d.Name), Kind: smiAgentCapabilities, Status: r.status(d.Status), Oid: r.oid(d.Oid)}
			n.Description, n.HasDescription = r.description(d.Description)
			node(n)
		case *syntax.TrapTypeNode:
			n := smiNode{Name: r.str(d.Name), Pos: r.pos(d.Name), Kind: smiTrapType, TrapNumber: r.str(d.Value)}
			n.Description, n.HasDescription = r.description(d.Description)
			node(n)
		case *syntax.ValueAssignmentNode:
			node(smiNode{Name: r.str(d.Name), Pos: r.pos(d.Name), Kind: smiValue, Oid: r.oid(d.Oid)})

		case *syntax.TextualConventionNode:
			t := smiType{Name: r.str(d.Name), Pos: r.pos(d.Name), TC: true, Syntax: r.clauseSyntax(d.Syntax), Status: r.status(d.Status)}
			t.Description, _ = r.description(d.Description)
			out.Order = append(out.Order, smiRefTo{'t', len(out.Types)})
			out.Types = append(out.Types, t)
		case *syntax.TypeAssignmentNode:
			t := smiType{Name: r.str(d.Name), Pos: r.pos(d.Name)}
			switch d.Syntax.(type) {
			case *syntax.SequenceSyntaxNode:
				t.Construct = "SEQUENCE"
			case *syntax.ChoiceSyntaxNode:
				t.Construct = "CHOICE"
			case *syntax.TaggedSyntaxNode:
			default:
				t.Syntax = r.syntaxOf(d.Syntax)
			}
			out.Order = append(out.Order, smiRefTo{'t', len(out.Types)})
			out.Types = append(out.Types, t)

		case *syntax.MacroDefinitionNode:
			out.Order = append(out.Order, smiRefTo{'m', len(out.Macros)})
			out.Macros = append(out.Macros, smiMacro{Name: r.str(d.Name), Pos: r.pos(d.Name)})
		}
		// An ErrorNode is what the parser could not read: the syntax error
		// already says where, and it defines nothing.
	}
	return out
}
