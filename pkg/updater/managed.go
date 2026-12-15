package updater

import (
	"os"
	"strings"

	"SnmpLens/pkg/flatpak"
)

// Channel names the distribution that built this copy, when it is not one of
// SnmpLens's own releases. It is the one thing a downstream packager must set:
//
//	-ldflags "-X SnmpLens/pkg/updater.Channel=flathub"
//
// Non-empty means the copy is updated by that channel and never by the
// updater, whatever the platform's detection finds. A build from source has no
// other way to say so: Flathub's copy is a Flatpak exactly as the bundle
// SnmpLens publishes is, and the updater would otherwise send it to that
// bundle — another origin, installed over the store's. A prebuilt package (the
// AUR's, Scoop's) cannot set it, and is found on disk instead.
var Channel = ""

// The managers the updater names. The renderer gives each its display name
// (frontend/src/utils/updateManager.js, held to this list by its test); any
// other Channel value is shown as it is written.
const (
	managerScoop   = "scoop"
	managerChoco   = "choco"
	managerBrew    = "brew"
	managerPacman  = "pacman"
	managerFlathub = "flathub"
)

// route is how this copy is updated: a release asset and the way it is
// applied, or — for a copy a package manager owns — what updates it instead.
type route struct {
	asset string
	mode  applyMode

	// For applyManaged only.
	manager string // what updates the copy; "" when nothing names it (a copy in a system directory)
	pkg     string // the package's name, when the manager's record gives one
	command string // the command that updates it, when there is one
}

// managedBy is the route of a copy a package manager updates.
func managedBy(manager, pkg, command string) route {
	return route{mode: applyManaged, manager: manager, pkg: pkg, command: command}
}

// plan decides how this copy is updated: by what Channel says, else by what
// the platform finds (target, in apply_<goos>.go).
func plan() route {
	if r, ok := channelRoute(Channel); ok {
		return r
	}
	return target()
}

// channelRoute is the route a link-time Channel decides. The command is given
// for the channels whose command is known and names one package; for any
// other, the renderer says which channel updates the copy and nothing more.
func channelRoute(channel string) (route, bool) {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		return route{}, false
	}
	switch strings.ToLower(ch) {
	case managerFlathub:
		return managedBy(managerFlathub, "", "flatpak update "+flatpak.ID()), true
	case managerScoop:
		return managedBy(managerScoop, "", "scoop update snmplens"), true
	case managerChoco:
		return managedBy(managerChoco, "", chocoCommand), true
	case managerBrew:
		return managedBy(managerBrew, "", brewCommand), true
	}
	return managedBy(ch, "", ""), true
}

const (
	chocoCommand = "choco upgrade snmplens"
	brewCommand  = "brew upgrade --cask snmplens"
)

func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}
