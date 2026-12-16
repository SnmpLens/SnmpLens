//go:build !windows && !darwin && !js

package native

import (
	"strings"
	"testing"

	"SnmpLens/internal/app"
)

// zenity, where no portal answers, is asked what the portal would be.
func TestZenityIsAskedWhatThePortalWouldBe(t *testing.T) {
	csv := []app.FileFilter{{DisplayName: "CSV", Pattern: "*.csv;*.txt"}}
	for _, c := range []struct {
		c    choice
		want string
	}{
		{choice{title: "Export", name: "a.csv", save: true, filters: csv}, "--file-selection|--title=Export|--save|--filename=a.csv|--file-filter=CSV | *.csv *.txt"},
		{choice{title: "MIBs", multiple: true, filters: csv}, "--file-selection|--title=MIBs|--multiple|--separator=\n|--file-filter=CSV | *.csv *.txt"},
		{choice{title: "Folder", directory: true, filters: csv}, "--file-selection|--title=Folder|--directory"},
	} {
		if got := strings.Join(zenityArgs(c.c), "|"); got != c.want {
			t.Errorf("%+v:\n%q\nwant\n%q", c.c, got, c.want)
		}
	}
}
