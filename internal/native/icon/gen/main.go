// Command gen writes internal/native/icon/lucide_gen.go from the webview's
// icons (frontend/src/icons.js), so that both windows draw the same ones. Run
// from the repository's root:
//
//	go run ./internal/native/icon/gen
package main

import (
	"log"
	"os"

	"SnmpLens/internal/native/icon"
)

func main() {
	src, err := os.ReadFile("frontend/src/icons.js")
	if err != nil {
		log.Fatal(err)
	}
	icons, err := icon.ParseIconsJS(string(src))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("internal/native/icon/lucide_gen.go", []byte(icon.GoSource(icons)), 0o644); err != nil {
		log.Fatal(err)
	}
}
