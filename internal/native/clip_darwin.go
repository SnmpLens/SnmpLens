package native

import "os/exec"

// richScript sets the general pasteboard to its HTML and its text at once,
// through JavaScript for Automation's bridge to AppKit; both come as
// arguments, never as the script's text.
const richScript = `function run(argv) {
	ObjC.import('AppKit');
	const pb = $.NSPasteboard.generalPasteboard;
	pb.clearContents;
	pb.setStringForType($(argv[0]), $.NSPasteboardTypeHTML);
	pb.setStringForType($(argv[1]), $.NSPasteboardTypeString);
}`

// writeRich puts the HTML and the text on the pasteboard together.
func writeRich(markup, plain string) error {
	return exec.Command("osascript", "-l", "JavaScript", "-e", richScript, markup, plain).Run()
}
