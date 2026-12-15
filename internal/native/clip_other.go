//go:build !windows && !darwin

package native

import "errors"

// writeRich has no HTML to offer on Linux: Gio holds the clipboard there and
// offers text alone, and wl-copy or xclip would each offer one type, so a
// paste into a terminal would find nothing. The table goes as tab-separated
// text, which LibreOffice pastes as a table.
func writeRich(markup, plain string) error {
	return errors.New("no rich clipboard here")
}
