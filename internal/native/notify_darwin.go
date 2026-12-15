package native

import "os/exec"

// scriptNotifier tells the desktop through AppleScript's display
// notification, as the dialogs are AppleScript's.
type scriptNotifier struct{}

func systemNotifier([]byte) notifier { return scriptNotifier{} }

// Notify passes the title and the body as the script's arguments, never its
// text, behind a first argument of its own: osascript reads options until
// the first argument that is not one, and what follows is the script's even
// when it starts with a dash.
func (scriptNotifier) Notify(title, body string, sound bool) error {
	line := `display notification (item 3 of argv) with title (item 2 of argv)`
	if sound {
		line += ` sound name "Funk"`
	}
	return exec.Command("osascript", "-e", "on run argv", "-e", line, "-e", "end run", "SnmpLens", title, body).Run()
}
