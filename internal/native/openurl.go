//go:build !js

package native

import (
	"log"
	"os/exec"
	"runtime"
	"strings"
)

// openURL opens a web address in the person's browser. Only a web address: the
// system's opener runs whatever handler a scheme names, and what reaches here
// may come from a release's metadata.
func openURL(url string) {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		log.Printf("native: not opening %q: not a web address", url)
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("native: opening %s: %v", url, err)
		return
	}
	go func() { _ = cmd.Wait() }()
}
