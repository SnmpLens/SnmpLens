package mib

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	gm "github.com/gosnmp/gomib/mib"
)

// The loaded MIBs asked by name, for an asker that writes names rather than
// clicking a tree: the MCP server (internal/mcpserver). The renderer and the
// native window have the tree in hand and never ask this way.

// ObjectInfo is what the loaded MIBs say of one OID.
type ObjectInfo struct {
	Oid    string
	Name   string
	Module string
	// Also are the other modules that define it, the loaded ones.
	Also []string
	// Instance is what of the OID asked for is below the object named: the
	// "3" of ifDescr.3, or the arcs no loaded MIB names.
	Instance string
	Kind     string
	Syntax   string
	Access   string
	Status   string
	Units    string
	// Writing is how its values are written, by its MIB.
	Writing Writing
	// WireType is the ASN.1 type a SET carries it as, and Sizes how many octets one of octets
	// may have, none when its MIB does not say.
	WireType string
	Sizes    []Size
	// Ranges is what a number of it may be, none when its MIB does not say.
	Ranges      []Range
	Description string
	EnumValues  map[string]int64
	// Vendor is whose the OID is under enterprises, when no loaded MIB says.
	Vendor string
	// Children are the names directly below, in the order of their OIDs.
	Children []string
}

// OIDOf is the OID a query names: dotted numbers as they are, an object's
// name with or without its module ("IF-MIB::ifDescr", "ifDescr"), and either
// with an instance after it ("ifDescr.3").
func (s *Service) OIDOf(query string) (string, error) {
	return oidOf(loaded().mib, query)
}

func oidOf(m *gm.Mib, query string) (string, error) {
	query = strings.TrimSpace(query)
	id, err := m.ResolveOID(query)
	if err != nil {
		return "", fmt.Errorf("%q is neither an OID nor a name the loaded MIBs define: %w", query, err)
	}
	return id.String(), nil
}

// Describe says what the loaded MIBs know of what query names (OIDOf). An OID
// below what they define is described by the closest object above it, the rest
// in Instance.
func (s *Service) Describe(query string) (ObjectInfo, error) {
	w := loaded()
	m := w.mib
	oid, err := oidOf(m, query)
	if err != nil {
		return ObjectInfo{}, err
	}
	n, id, err := gomibLookup(m, oid)
	if err != nil {
		return ObjectInfo{}, err
	}
	if n == nil {
		return ObjectInfo{}, fmt.Errorf("no loaded MIB defines anything on the path of %s", oid)
	}
	info := describeNode(n)
	info.Vendor = vendorOf(id, n)
	info.Also = alsoIn(w, n)
	if at := n.OID(); len(id) > len(at) {
		arcs := make([]string, 0, len(id)-len(at))
		for _, a := range id[len(at):] {
			arcs = append(arcs, strconv.FormatUint(uint64(a), 10))
		}
		info.Instance = strings.Join(arcs, ".")
	}
	for _, c := range n.Children() {
		if c.Name() != "" {
			info.Children = append(info.Children, c.Name())
		}
	}
	return info, nil
}

// alsoIn are the modules asked for that define n too, beside the one it is described from.
func alsoIn(w *world, n *gm.Node) []string {
	var out []string
	for _, name := range w.modules {
		mod := w.mib.Module(name)
		if mod == nil || mod == n.Module() {
			continue
		}
		if here := mod.Node(n.Name()); here == n {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func describeNode(n *gm.Node) ObjectInfo {
	info := ObjectInfo{
		Oid: n.OID().String(), Name: n.Name(), Kind: gomibKind(n.Kind()), Status: gomibStatusOf(n),
		Description: gomibDescription(n),
	}
	if mod := n.Module(); mod != nil {
		info.Module = mod.Name()
	}
	if o := n.Object(); o != nil {
		info.Syntax, info.Access, info.Units, info.EnumValues = gomibSyntax(o), gomibAccess(o.Access()), o.Units(), gomibEnums(o)
		info.Writing = writingOf(o)
		info.WireType, info.Sizes, info.Ranges = gomibWireType(o.Type()), sizesOf(o), rangesOf(o)
	}
	return info
}

// SearchObjects lists the objects and notifications of the loaded MIBs whose
// name or description holds every word of text, whatever its case: those named
// so first, the name whole, then its beginning, then a part. It gives at most
// limit, and how many there are.
func (s *Service) SearchObjects(text string, limit int) (found []ObjectInfo, total int) {
	words := strings.Fields(strings.ToLower(text))
	if len(words) == 0 {
		return nil, 0
	}
	whole := strings.Join(words, "")
	type match struct {
		rank int
		node *gm.Node
	}
	var matches []match
	seen := map[string]bool{}
	for _, mod := range loaded().mib.Modules() {
		if isSuccessorModule(mod.SourcePath()) {
			continue
		}
		for _, n := range mod.Nodes() {
			if n.Name() == "" || (n.Object() == nil && n.Notification() == nil) {
				continue
			}
			name := strings.ToLower(n.Name())
			rank := 3
			switch {
			case name == whole:
				rank = 0
			case strings.HasPrefix(name, whole):
				rank = 1
			case holdsAll(name, words):
				rank = 2
			case !holdsAll(name+" "+strings.ToLower(rawDescription(n)), words):
				continue
			}
			if oid := n.OID().String(); !seen[oid] {
				seen[oid] = true
				matches = append(matches, match{rank, n})
			}
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), slices.Compare(a.node.OID(), b.node.OID()))
	})
	for _, m := range matches[:min(max(limit, 0), len(matches))] {
		found = append(found, describeNode(m.node))
	}
	return found, len(matches)
}

func holdsAll(s string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}
