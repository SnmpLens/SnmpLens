package i18n

import "os"

// System is the language the person's system speaks, as a browser would give
// it to the webview: the environment's locale where one is set (LC_ALL, then
// LC_MESSAGES, then LANG, POSIX's order), else the platform's own setting.
func System() string {
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		// "C" and "POSIX" name no language.
		if l := os.Getenv(v); l != "" && l != "C" && l != "POSIX" {
			return l
		}
	}
	return platformLanguage()
}
