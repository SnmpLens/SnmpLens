//go:build !windows && !darwin

package i18n

// platformLanguage is nothing beyond the environment: on Linux and the BSDs
// the locale IS the environment, which WebKitGTK reads too.
func platformLanguage() string { return "" }
