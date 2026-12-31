package native

import (
	"slices"
	"strings"
)

// What the window offers on a node of the MIB tree, from what Go's tree says
// of it: utils/mibNode.js, whose lists mibnode_test.go holds these to, as
// mibcontract.test.mjs holds that file to the engine.
var (
	// valueKinds are objects with a value: GET, GETNEXT, and SET when
	// writable.
	valueKinds = []string{"Scalar", "Column"}
	// walkKinds are subtrees: walked, and read in bulk.
	walkKinds = []string{"Table", "Row", "Node", "Group"}
	// tableKinds are walked as a table.
	tableKinds = []string{"Table", "Row"}
)

func canGet(kind string) bool  { return slices.Contains(valueKinds, kind) }
func canWalk(kind string) bool { return slices.Contains(walkKinds, kind) }

// offersWalk says whether a walk is offered on a node: a subtree's, as the
// webview's, and this window's alone, an object's own instances — every row of
// one column.
func offersWalk(kind string) bool { return canWalk(kind) || canGet(kind) }

func canWalkAsTable(kind string) bool { return slices.Contains(tableKinds, kind) }

// normalAccess is the access filter's bucket for a node: read-only,
// read-write, not-accessible.
func normalAccess(access string) string {
	if access == "" {
		return "unknown"
	}
	a := strings.ToLower(access)
	switch {
	case strings.Contains(a, "write"):
		return "read-write"
	case a == "readonly" || a == "read-only":
		return "read-only"
	case a == "notaccessible" || a == "not-accessible":
		return "not-accessible"
	}
	return a
}

// writable says whether a SET is offered: when the MIB says nothing, it is.
func writable(access string) bool {
	return access == "" || strings.Contains(strings.ToLower(access), "write")
}

// kindIcon is the icon a node's kind is drawn with, TreeNode.svelte's.
func kindIcon(kind string) string {
	switch kind {
	case "Scalar":
		return "circle-dot"
	case "Column":
		return "columns-3"
	case "Table":
		return "table"
	case "Notification":
		return "bell"
	case "Node":
		return "folder"
	case "Group":
		return "layers"
	}
	return "file"
}
