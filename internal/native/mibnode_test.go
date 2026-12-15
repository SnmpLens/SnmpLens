package native

import (
	"os"
	"regexp"
	"slices"
	"testing"
)

// The kinds that offer GET, a walk and a table are the renderer's, list for
// list: the two windows offer the same actions on the same node.
func TestTheNodeKindsAreTheWebviews(t *testing.T) {
	src, err := os.ReadFile("../../frontend/src/utils/mibNode.js")
	if err != nil {
		t.Fatal(err)
	}
	for name, ours := range map[string][]string{"VALUE_KINDS": valueKinds, "WALK_KINDS": walkKinds, "TABLE_KINDS": tableKinds} {
		m := regexp.MustCompile(`export const ` + name + ` = \[([^\]]*)\]`).FindSubmatch(src)
		if m == nil {
			t.Fatalf("mibNode.js no longer declares %s", name)
		}
		var theirs []string
		for _, q := range regexp.MustCompile(`'([^']+)'`).FindAllSubmatch(m[1], -1) {
			theirs = append(theirs, string(q[1]))
		}
		if !slices.Equal(theirs, ours) {
			t.Errorf("%s is %v in mibNode.js and %v here", name, theirs, ours)
		}
	}
	// The kind icons are TreeNode.svelte's.
	tree, err := os.ReadFile("../../frontend/src/TreeNode.svelte")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`'(\w+)': '([a-z0-9-]+)'`).FindAllSubmatch(tree, -1) {
		if got := kindIcon(string(m[1])); got != string(m[2]) {
			t.Errorf("a %s is drawn with %s there and %s here", m[1], m[2], got)
		}
	}
}

func TestTheAccessIsReadAsTheWebviewReadsIt(t *testing.T) {
	for access, want := range map[string]string{
		"": "unknown", "read-only": "read-only", "readonly": "read-only", "read-write": "read-write",
		"read-create": "read-create", "write-only": "read-write", "not-accessible": "not-accessible",
		"NotAccessible": "not-accessible", "accessible-for-notify": "accessible-for-notify",
	} {
		if got := normalAccess(access); got != want {
			t.Errorf("%q is %q, want %q", access, got, want)
		}
	}
	for access, want := range map[string]bool{"": true, "read-write": true, "read-only": false, "read-create": false, "ReadWrite": true} {
		if got := writable(access); got != want {
			t.Errorf("%q writable %v", access, got)
		}
	}
}
