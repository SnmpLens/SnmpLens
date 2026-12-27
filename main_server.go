//go:build serveronly

package main

import (
	"fmt"
	"log"
	"os"
	// The time zones, for a computer that has none, as a container: quiet hours are
	// those of a clock on a wall.
	_ "time/tzdata"

	"SnmpLens/internal/app"
	"SnmpLens/internal/cli"
)

// main is SnmpLens without its windows, for a computer that has no screen: the server
// for several people (internal/server), the supervision alone and an agent's server, as
// `SnmpLens server`, `--headless` and `mcp` are in any other build. It links no C and
// needs nothing installed:
//
//	CGO_ENABLED=0 go build -tags serveronly .
func main() {
	log.SetOutput(os.Stderr)
	handled, code := cli.Run(os.Args[1:], app.Options{MIBs: mibs, Presets: presets, Locales: sentences(), Docs: docs()})
	if !handled {
		fmt.Fprintln(os.Stderr, "SnmpLens: this build opens no window. SnmpLens server serves, and SnmpLens --help says what else there is.")
		code = 2
	}
	os.Exit(code)
}
