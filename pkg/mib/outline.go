package mib

// The outline: what this file DEFINES, in the order it defines it.
//
// The question in front of somebody editing a vendor MIB is "where is
// ifXEntry", and the answer is four hundred lines further down. A MIB has no
// indentation to navigate by and no folding to collapse — every definition
// starts hard against the left margin — so scrolling is the only tool, and a
// 185 KB file is a lot of scrolling.
//
// It costs NOTHING. AnalyseAll already parses the buffer once, 350 ms after
// every pause in typing, and every field below comes off that same parse — no
// second pass, and nothing of the loaded MIBs. An outline built from the loaded
// tree instead would describe the file as it was when it was last loaded,
// which for a file being edited is the one description that is wrong.

// Outline kinds. Not the SMI's own vocabulary but the reader's: what the thing
// IS in the tree, which is what somebody scanning a list wants to tell apart.
const (
	OutlineModule       = "module"
	OutlineObject       = "object"
	OutlineTable        = "table"
	OutlineRow          = "row"
	OutlineIdentity     = "identity"
	OutlineNotification = "notification"
	OutlineGroup        = "group"
	OutlineCompliance   = "compliance"
	OutlineCapabilities = "capabilities"
	OutlineTrap         = "trap"
	OutlineNode         = "node"
	OutlineType         = "type"
	OutlineMacro        = "macro"
)

// OutlineItem is one definition, with where it is and what it says about
// itself.
type OutlineItem struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Line and Column are 1-based, like every position in this package.
	Line   int `json:"line"`
	Column int `json:"column"`
	// Parent is the name this definition is placed under — the first
	// sub-identifier of `::= { parent n }` — and SubID the number after it.
	// Together they are what makes an outline a TREE rather than a list.
	Parent string `json:"parent,omitempty"`
	SubID  string `json:"subId,omitempty"`
	// Syntax, Access and Status are the three things a reader checks before
	// scrolling to a definition, so the list carries them instead of making the
	// scroll the way to find out.
	Syntax string `json:"syntax,omitempty"`
	Access string `json:"access,omitempty"`
	Status string `json:"status,omitempty"`
	// Description is the first line only. The whole DESCRIPTION of a single
	// object routinely runs longer than this entire structure.
	Description string `json:"description,omitempty"`
}

// outlineOf reads the definitions out of an already-parsed module, in the
// order the file defines them.
//
// A parse that FAILED still has a module for everything it managed to read —
// gomib's parser goes on at the next definition — so the outline of a file with
// a syntax error on line 412 still lists what comes before it and after it.
// That is the moment an outline is most useful and the easiest one to drop by
// accident.
func outlineOf(module *smiModule) []OutlineItem {
	out := []OutlineItem{}
	if module == nil {
		return out
	}
	for _, ref := range module.Order {
		switch ref.List {
		case 'i':
			id := module.Identity
			out = append(out, OutlineItem{
				Name: id.Name, Kind: OutlineModule,
				Line: id.Pos.Line, Column: id.Pos.Column,
				Description: firstLine(id.Description),
			})
		case 't':
			t := &module.Types[ref.Index]
			item := OutlineItem{Name: t.Name, Kind: OutlineType, Line: t.Pos.Line, Column: t.Pos.Column}
			switch {
			case t.TC:
				item.Syntax = syntaxName(t.Syntax)
				item.Status = t.Status
				item.Description = firstLine(t.Description)
			case t.Construct != "":
				item.Syntax = t.Construct
			}
			out = append(out, item)
		case 'n':
			out = append(out, outlineNode(&module.Nodes[ref.Index]))
		case 'm':
			m := module.Macros[ref.Index]
			out = append(out, OutlineItem{Name: m.Name, Kind: OutlineMacro, Line: m.Pos.Line, Column: m.Pos.Column})
		}
	}
	return out
}

func outlineNode(n *smiNode) OutlineItem {
	item := OutlineItem{
		Name: n.Name, Kind: OutlineNode,
		Line: n.Pos.Line, Column: n.Pos.Column,
		Status: n.Status, Description: firstLine(n.Description),
	}
	switch n.Kind {
	case smiObjectType:
		item.Kind = OutlineObject
		if n.Syntax != nil && n.Syntax.SequenceOf != "" {
			item.Kind = OutlineTable
		} else if len(n.Index) > 0 || n.Augments != nil {
			item.Kind = OutlineRow
		}
		item.Syntax = syntaxName(n.Syntax)
		item.Access = n.Access
	case smiObjectIdentity:
		item.Kind = OutlineIdentity
	case smiNotificationType:
		item.Kind = OutlineNotification
	case smiObjectGroup, smiNotificationGroup:
		item.Kind = OutlineGroup
	case smiModuleCompliance:
		item.Kind = OutlineCompliance
	case smiAgentCapabilities:
		item.Kind = OutlineCapabilities
	case smiTrapType:
		item.Kind = OutlineTrap
		item.Status = ""
		item.SubID = n.TrapNumber
	}

	if n.Oid != nil && len(n.Oid.Subs) > 0 {
		item.Parent = n.Oid.Subs[0].Name
		item.SubID = n.Oid.Subs[len(n.Oid.Subs)-1].Number
	}
	return item
}

// syntaxName renders a SYNTAX clause as the one word a reader scans for.
//
// Not the full clause: "INTEGER { up(1), down(2), testing(3) }" is the whole
// point of opening the definition, and putting it in the list turns a column
// into a paragraph.
func syntaxName(s *smiSyntax) string {
	switch {
	case s == nil:
		return ""
	case s.SequenceOf != "":
		return "SEQUENCE OF " + s.SequenceOf
	case s.Name == "":
		return ""
	case s.Enum:
		return s.Name + " {…}"
	}
	return s.Name
}
