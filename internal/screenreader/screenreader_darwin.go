//go:build darwin

package screenreader

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

// VoiceOver, as AppKit says it: NSWorkspace's isVoiceOverEnabled, which asks
// for no permission, where reading com.apple.universalaccess may need one.
static int voiceOverOn(void) {
	@autoreleasepool {
		if (@available(macOS 10.13, *)) {
			return [[NSWorkspace sharedWorkspace] isVoiceOverEnabled] ? 1 : 0;
		}
		return 0;
	}
}
*/
import "C"

func active() bool { return C.voiceOverOn() != 0 }
