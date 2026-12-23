package native

import (
	"strings"
	"testing"

	"SnmpLens/internal/app"
)

// The script asks with its arguments, and names types by extension only.
func TestTheAppleScriptAsksWithItsArguments(t *testing.T) {
	filters := []app.FileFilter{{DisplayName: "CSV", Pattern: `*.csv;*.x"y`}}
	open := appleScriptFor(choice{title: `say "hi"`, filters: filters})
	if !strings.Contains(open, `choose file with prompt (item 1 of argv) of type {"csv"})`) || strings.Contains(open, "hi") {
		t.Errorf("open:\n%s", open)
	}
	// A filter that takes any file names no type: a MIB often has no extension.
	if any := appleScriptFor(choice{filters: []app.FileFilter{{Pattern: "*.mib;*"}}}); strings.Contains(any, "of type") {
		t.Errorf("any file:\n%s", any)
	}
	save := appleScriptFor(choice{save: true, name: "x.csv", filters: filters})
	if !strings.Contains(save, "default name (item 2 of argv)") || strings.Contains(save, "x.csv") {
		t.Errorf("save:\n%s", save)
	}
	if many := appleScriptFor(choice{multiple: true}); !strings.Contains(many, "with multiple selections allowed") || !strings.Contains(many, "return out") {
		t.Errorf("several:\n%s", many)
	}
	if folder := appleScriptFor(choice{directory: true}); !strings.Contains(folder, "choose folder") {
		t.Errorf("a folder:\n%s", folder)
	}
}
