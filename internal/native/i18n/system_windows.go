package i18n

import "golang.org/x/sys/windows"

// platformLanguage is the first of the user's display languages, which is
// what WebView2 gives the webview as navigator.language.
func platformLanguage() string {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(langs) == 0 {
		return ""
	}
	return langs[0]
}
