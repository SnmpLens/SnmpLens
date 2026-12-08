package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A dry run of the release checks that every package the release would publish
// was built, from a list of its own, since it never reaches the step that
// publishes them. A package added to one list and not the other is a dry run
// that passes while the release fails on a missing file — or a release that
// publishes what no dry run ever built.
func TestADryRunChecksWhatTheReleasePublishes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout ends its lines with CRLF.
	workflow := strings.ReplaceAll(string(raw), "\r\n", "\n")

	_, published, ok := strings.Cut(workflow, "name: Create GitHub Release")
	if !ok {
		t.Fatal(`release.yml has no "Create GitHub Release" step`)
	}
	var released []string
	for _, line := range strings.Split(published, "\n") {
		name, ok := strings.CutPrefix(strings.TrimSpace(line), "artifacts/")
		if !ok {
			if len(released) > 0 {
				break
			}
			continue
		}
		// The manifest and its signature are made by the release itself.
		if !strings.HasPrefix(name, "SnmpLens-checksums.txt") {
			released = append(released, name)
		}
	}

	_, loop, ok := strings.Cut(workflow, "for asset in \\\n")
	if !ok {
		t.Fatal("release.yml's dry run has no list of packages to check")
	}
	loop, _, _ = strings.Cut(loop, "\n          do\n")
	var checked []string
	for _, line := range strings.Split(loop, "\n") {
		if name := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), "\\")); name != "" {
			checked = append(checked, name)
		}
	}

	slices.Sort(released)
	slices.Sort(checked)
	if len(released) == 0 || !slices.Equal(released, checked) {
		t.Errorf("the release publishes %v\nand its dry run checks %v", released, checked)
	}
}
