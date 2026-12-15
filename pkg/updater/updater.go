// Package updater implements assisted in-app updates backed by GitHub Releases.
//
// The flow is: CheckForUpdate() queries the repository's latest release through
// the GitHub API and compares its tag against the build-time Version. If a newer
// release exists, DownloadAndApply() fetches the platform-appropriate asset,
// verifies its SHA-256 against the release checksums file, and applies it
// (self-replace + relaunch, launch installer, or open the browser as a
// fallback — see the platform-specific apply_*.go files). A copy a package
// manager owns is never updated behind its back: the check still announces the
// release, and says what updates the copy instead (managed.go).
package updater

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

// applyMode describes how a downloaded update is applied on the current platform.
type applyMode int

const (
	applyReplace   applyMode = iota // self-replace the running binary, then relaunch
	applyInstaller                  // run the downloaded installer, then quit
	applyBrowser                    // open the asset URL in the browser (no download)
	applyManaged                    // a package manager updates this copy: announce, never apply
)

// UpdateInfo is the result of a check. It crosses the Wails bridge to the
// frontend, so every exported field is serialized to JSON.
type UpdateInfo struct {
	Available      bool   `json:"available"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	ReleaseNotes   string `json:"releaseNotes"`
	ReleaseURL     string `json:"releaseUrl"`
	PublishedAt    string `json:"publishedAt"`
	AssetName      string `json:"assetName"`
	AssetURL       string `json:"assetUrl"`
	// CanSelfApply is true when the update can be installed from within the app
	// (self-replace or installer). When false the frontend offers a plain
	// "Download" button that opens the browser.
	CanSelfApply bool `json:"canSelfApply"`

	// Managed is true when a package manager — Scoop, Chocolatey, Homebrew,
	// pacman, Flathub, or one nothing names — owns this copy. The update is
	// announced and not offered: replacing the files behind the manager's back
	// leaves its record naming a version that is no longer there, and its next
	// upgrade working from that. Manager names it ("" when nothing does),
	// Package is the package's name when the manager's record gives one, and
	// UpdateCommand the command that updates it, when there is one.
	Managed       bool   `json:"managed"`
	Manager       string `json:"manager,omitempty"`
	Package       string `json:"package,omitempty"`
	UpdateCommand string `json:"updateCommand,omitempty"`

	// Error says why the check could not be answered.
	//
	// It exists because App.CheckForUpdate returns no error across the bridge:
	// a failed check produced the zero value, Available was false, and the
	// renderer said "You're on the latest version". Every reason a check fails
	// — no network, GitHub rate-limiting, a proxy, a refused response — was
	// reported to the operator as reassurance. In a product whose updates carry
	// security fixes, "I could not ask" and "there is nothing new" are not the
	// same answer, and the difference is exactly the one an operator needs.
	Error string `json:"error,omitempty"`
}

// pending caches the details needed by DownloadAndApply between the check and
// the user confirming the install.
type pending struct {
	version        string
	assetURL       string
	assetName      string
	checksumURL    string
	checksumSigURL string
	mode           applyMode
	manager        string // applyManaged: what updates the copy
}

// Service checks for and applies updates for a single GitHub repository.
type Service struct {
	owner  string
	repo   string
	client *http.Client

	mu      sync.Mutex
	ctx     context.Context
	quit    func()
	hooks   Hooks
	pending *pending
}

// Hooks is what the updater asks of the window it runs in. The package knows
// no window: whichever one the application runs in hands its own. A nil hook
// does nothing — a check from a test, or a run with no window.
type Hooks struct {
	// Emit says how far a download has got ("update:progress", a percentage).
	Emit func(name string, data ...interface{})
	// OpenURL sends the person to a release asset this platform installs by
	// hand.
	OpenURL func(url string)
}

// SetHooks gives the updater the window's hooks.
func (s *Service) SetHooks(h Hooks) {
	s.mu.Lock()
	s.hooks = h
	s.mu.Unlock()
}

func (s *Service) emit(name string, data ...interface{}) {
	s.mu.Lock()
	emit := s.hooks.Emit
	s.mu.Unlock()
	if emit != nil {
		emit(name, data...)
	}
}

// NewService creates an updater for github.com/<owner>/<repo>.
func NewService(owner, repo string) *Service {
	return &Service{
		owner:  owner,
		repo:   repo,
		client: &http.Client{}, // per-request context deadlines; downloads may be large
	}
}

// SetContext stores the context downloads are made under.
func (s *Service) SetContext(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	cleanupLeftoverOld()
}

// SetQuit sets how the application exits so an update can replace it.
//
// The runtime's own Quit goes through OnBeforeClose, which hides the window to
// the tray while background mode is on: the update then hid the window and
// left the process running — holding the executable the installer must
// replace, and, after a self-replace, the old version running in the tray
// while the new one it had just started gave way to it.
func (s *Service) SetQuit(quit func()) {
	s.mu.Lock()
	s.quit = quit
	s.mu.Unlock()
}

// quitApp exits through the quit SetQuit gave. Without one — a test — the
// process is left running, which is never what an update wants, so it is said.
func (s *Service) quitApp() {
	s.mu.Lock()
	quit := s.quit
	s.mu.Unlock()
	if quit == nil {
		log.Printf("updater: no way to quit was given; the update waits for the next start")
		return
	}
	quit()
}

func (s *Service) context() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

// CheckForUpdate queries the latest release and reports whether it is newer than
// the running build. Dev/local builds always report "no update".
func (s *Service) CheckForUpdate() (UpdateInfo, error) {
	info := UpdateInfo{CurrentVersion: displayVersion(Version)}

	if isDevVersion() {
		return info, nil
	}

	ctx, cancel := context.WithTimeout(s.context(), 15*time.Second)
	defer cancel()

	rel, err := s.latestRelease(ctx)
	if err != nil {
		return info, err
	}

	info.LatestVersion = displayVersion(rel.TagName)
	info.ReleaseNotes = strings.TrimSpace(rel.Body)
	info.ReleaseURL = rel.HTMLURL
	info.PublishedAt = rel.PublishedAt

	if !isNewer(Version, rel.TagName) {
		return info, nil // already up to date
	}

	r := plan()
	if r.mode == applyManaged {
		// No asset is looked for: the manager fetches what it fetches, and a
		// release without, say, the Linux binary is no reason to stay silent
		// about it to a copy Scoop installed.
		info.Available = true
		info.Managed = true
		info.Manager = r.manager
		info.Package = r.pkg
		info.UpdateCommand = r.command
		s.mu.Lock()
		s.pending = &pending{version: rel.TagName, mode: applyManaged, manager: r.manager}
		s.mu.Unlock()
		return info, nil
	}

	assetURL := rel.assetURL(r.asset)
	if assetURL == "" {
		return info, fmt.Errorf("release %s has no asset %q for this platform", rel.TagName, r.asset)
	}

	info.Available = true
	info.AssetName = r.asset
	info.AssetURL = assetURL
	info.CanSelfApply = r.mode != applyBrowser

	s.mu.Lock()
	s.pending = &pending{
		version:        rel.TagName,
		assetURL:       assetURL,
		assetName:      r.asset,
		checksumURL:    rel.assetURL(checksumsAsset),
		checksumSigURL: rel.assetURL(checksumsAsset + ".sig"),
		mode:           r.mode,
	}
	s.mu.Unlock()

	return info, nil
}

// isNewer reports whether latest is a strictly greater semver than current.
// Non-semver inputs are treated conservatively (no update).
func isNewer(current, latest string) bool {
	c, l := normalizeVersion(current), normalizeVersion(latest)
	if !semver.IsValid(c) || !semver.IsValid(l) {
		return false
	}
	return semver.Compare(c, l) < 0
}

// normalizeVersion ensures a leading "v" so golang.org/x/mod/semver accepts it.
func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return v
	}
	if v[0] != 'v' && v[0] != 'V' {
		return "v" + v
	}
	return "v" + strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
}

// displayVersion strips a leading "v" for user-facing display.
func displayVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}
