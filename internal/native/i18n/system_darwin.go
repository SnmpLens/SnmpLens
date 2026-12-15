package i18n

import (
	"os/exec"
	"strings"
)

// platformLanguage is the first of the languages System Settings lists, which
// an application opened from the Finder has no LANG to say.
func platformLanguage() string {
	out, err := exec.Command("defaults", "read", "-g", "AppleLanguages").Output()
	if err != nil {
		return ""
	}
	// A property list: ( "fr-FR", "en-FR" ).
	for _, f := range strings.FieldsFunc(string(out), func(r rune) bool { return strings.ContainsRune("()\", \n\t", r) }) {
		return f
	}
	return ""
}
