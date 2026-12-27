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
// publishes what no dry run ever built. And one missing from the list attested is
// published with nothing that says where it was built.
func TestADryRunChecksWhatTheReleasePublishes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout ends its lines with CRLF.
	workflow := strings.ReplaceAll(string(raw), "\r\n", "\n")

	// The files a step names, but for those the release makes itself, of the others.
	made := []string{"SnmpLens-checksums.txt", "SnmpLens-checksums.txt.sig", "SnmpLens-notes.md", "SnmpLens-offline.tar.gz"}
	named := func(step string) []string {
		_, rest, ok := strings.Cut(workflow, "name: "+step)
		if !ok {
			t.Fatalf("release.yml has no %q step", step)
		}
		var files []string
		for _, line := range strings.Split(rest, "\n") {
			name, ok := strings.CutPrefix(strings.TrimSpace(line), "artifacts/")
			if !ok {
				if len(files) > 0 {
					break
				}
				continue
			}
			if !slices.Contains(made, name) {
				files = append(files, name)
			}
		}
		slices.Sort(files)
		return files
	}
	released, attested := named("Create GitHub Release"), named("Attest build provenance")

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

	slices.Sort(checked)
	if len(released) == 0 || !slices.Equal(released, checked) {
		t.Errorf("the release publishes %v\nand its dry run checks %v", released, checked)
	}
	for _, name := range made {
		if !strings.Contains(workflow, "            artifacts/"+name+"\n") {
			t.Errorf("the release does not publish %s", name)
		}
	}
	if !slices.Equal(released, attested) {
		t.Errorf("the release publishes %v\nand attests %v", released, attested)
	}
}
