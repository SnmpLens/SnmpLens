package native

import (
	"errors"
	"os/exec"
	"strings"
)

// chooseFiles asks through AppleScript's own dialogs, which are the system's.
// The title and the name are the script's arguments, never its text; both
// are the window's own words and a file name it made, so neither starts with
// a dash osascript would read as an option.
func chooseFiles(c choice) ([]string, error) {
	out, err := exec.Command("osascript", "-e", appleScriptFor(c), c.title, c.name).Output()
	if err != nil {
		// A dialog the person cancelled is error -128, "User canceled".
		var exit *exec.ExitError
		if errors.As(err, &exit) && strings.Contains(string(exit.Stderr), "-128") {
			return nil, nil
		}
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line != "" {
			paths = append(paths, line)
		}
	}
	return paths, nil
}

// appleScriptFor is the script asking for c: argv's first item is the
// prompt, its second the name a save proposes. The types are extensions this
// window wrote, kept to letters and digits.
func appleScriptFor(c choice) string {
	var types []string
	for _, f := range c.filters {
		for _, ext := range extensionsOf(f) {
			if strings.Trim(ext, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") == "" {
				types = append(types, `"`+ext+`"`)
			}
		}
	}
	ofType := ""
	if len(types) > 0 {
		ofType = " of type {" + strings.Join(types, ", ") + "}"
	}
	var body string
	switch {
	case c.save:
		body = `POSIX path of (choose file name with prompt (item 1 of argv) default name (item 2 of argv))`
	case c.directory:
		body = `POSIX path of (choose folder with prompt (item 1 of argv))`
	case c.multiple:
		body = `set out to ""
	repeat with f in (choose file with prompt (item 1 of argv)` + ofType + ` with multiple selections allowed)
		set out to out & POSIX path of f & linefeed
	end repeat
	return out`
	default:
		body = `POSIX path of (choose file with prompt (item 1 of argv)` + ofType + `)`
	}
	return "on run argv\n\tactivate\n\t" + body + "\nend run"
}
