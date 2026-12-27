package updater

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// releaseHosts are the hosts a GitHub release asset is served from.
//
// browser_download_url is github.com; the API also hands out
// objects.githubusercontent.com for the same bytes, and both are accepted so a
// change on GitHub's side does not break updating.
var releaseHosts = map[string]bool{
	"github.com":                           true,
	"www.github.com":                       true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
}

// checkReleaseHost refuses a download address that is not GitHub's.
func checkReleaseHost(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("the release names a download address that cannot be parsed")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("refusing to open the download over %q; it must be https", u.Scheme)
	}
	if !releaseHosts[strings.ToLower(u.Hostname())] {
		return fmt.Errorf("refusing to open a download from %q: a release asset is served "+
			"from GitHub, and this address is not", u.Hostname())
	}
	return nil
}

// refused says why a copy a package manager owns is not touched, nil for any other. The
// window offers nothing to install for such a copy; this is the
// refusal behind it, should anything ask anyway.
func (p *pending) refused() error {
	switch {
	case p == nil:
		return fmt.Errorf("no update ready; run a check first")
	case p.mode != applyManaged:
		return nil
	case p.manager == "":
		return fmt.Errorf("this copy belongs to the system's package manager, which updates it; SnmpLens does not replace it")
	}
	return fmt.Errorf("this copy is updated by %s; SnmpLens does not replace it", p.manager)
}

func (s *Service) waiting() *pending {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending
}

// DownloadAndApply downloads the pending update's asset, verifies its SHA-256
// against the signed list of the release, and applies it. For platforms/install
// methods that cannot be updated in place (macOS, Linux .deb) it simply opens
// the asset URL in the browser, which the native window does not ask for: see Fetch.
//
// On a successful self-apply the application relaunches and quits, so callers
// should not expect this method to return in that case.
func (s *Service) DownloadAndApply() error {
	p := s.waiting()
	if err := p.refused(); err != nil {
		return err
	}

	// Fallback: let the OS/browser handle formats we can't self-apply.
	//
	// This path applies nothing — the operator downloads the .dmg or .deb over
	// HTTPS and installs it by hand — so it is not the "install an unverified
	// binary" the self-apply path would be. What it DOES do is send the
	// operator to an address taken from the GitHub JSON, and that address is
	// the only thing here nobody checks. Anyone able to change what the app
	// reads back could point it at any host at all, and the operator would
	// have every reason to trust the destination: the application sent them.
	//
	// The self-apply path does not need this, because a redirected asset fails
	// the checksum from the signed manifest. This one has no such backstop, so
	// the host is checked instead.
	if p.mode == applyBrowser {
		if err := checkReleaseHost(p.assetURL); err != nil {
			return err
		}
		s.mu.Lock()
		open := s.hooks.OpenURL
		s.mu.Unlock()
		if open == nil {
			return fmt.Errorf("no browser to open %s in", p.assetURL)
		}
		open(p.assetURL)
		return nil
	}

	ctx := s.context()
	path, err := s.fetch(ctx, p, "")
	if err != nil {
		return err
	}
	defer os.Remove(path)

	switch p.mode {
	case applyReplace:
		return s.applyBinary(path)
	case applyInstaller:
		return s.runInstaller(ctx, path)
	default:
		return fmt.Errorf("unsupported apply mode")
	}
}

// ByHand is a package that takes somebody's rights to install.
type ByHand struct {
	// Path is where it is, checked, and Command what installs it: "" when SnmpLens has
	// opened it, as a disk image.
	Path, Command string
}

// Fetch downloads the pending update for somebody to install by hand, into dir, once it is
// known to be what we signed.
func (s *Service) Fetch(dir string) (ByHand, error) {
	p := s.waiting()
	if err := p.refused(); err != nil {
		return ByHand{}, err
	}
	at, err := s.fetch(s.context(), p, dir)
	if err != nil {
		return ByHand{}, err
	}
	// By its version: those of two releases have one name.
	path := filepath.Join(dir, strings.Replace(p.assetName, "SnmpLens-", "SnmpLens-"+p.version+"-", 1))
	if err := errors.Join(os.Chmod(at, 0o644), os.Rename(at, path)); err != nil {
		os.Remove(at)
		return ByHand{}, err
	}
	command, err := byHand(path)
	return ByHand{Path: path, Command: command}, err
}

// fetch downloads the package of an update into dir, "" for where temporary files go, and
// gives where it is once it is known to be the one of the signed list.
func (s *Service) fetch(ctx context.Context, p *pending, dir string) (path string, err error) {
	list, err := listOf(ctx, p.src, p.version)
	if err != nil {
		return "", err
	}
	want, err := list.Sum(p.assetName)
	if err != nil {
		return "", err
	}
	from, size, err := p.src.Open(ctx, p.assetName)
	if err != nil {
		return "", fmt.Errorf("downloading update: %w", err)
	}
	defer from.Close()
	f, err := os.CreateTemp(dir, "snmplens-update-*-"+p.assetName)
	if err != nil {
		return "", err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(f.Name())
			path = ""
		}
	}()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), &progressReader{emit: s.emit, reader: from, total: size}); err != nil {
		return "", fmt.Errorf("downloading update: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
		return "", fmt.Errorf("checksum mismatch: expected %s, got %s", want, got)
	}
	s.emit("update:progress", 100)
	return f.Name(), nil
}

// parseChecksum extracts the hex SHA-256 for asset from a `sha256sum`-format
// manifest ("<hex>  <name>", with an optional "*" binary-mode prefix on name).
func parseChecksum(manifest []byte, asset string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(manifest))
	for sc.Scan() {
		if sum, name, ok := listLine(sc.Text()); ok && name == asset {
			return sum, nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("no checksum entry for %s", asset)
}

// listLine is a file of a manifest and its sum, false for a line that is neither.
func listLine(line string) (sum, name string, ok bool) {
	line = strings.TrimSpace(line)
	// The `version v1.2.3` header has two fields like every checksum entry,
	// so without this it reaches the match below and answers "version" as
	// the SHA-256 of an asset named after the tag. Nothing is named that, so
	// it was harmless — but a parser that only works because no file has a
	// particular name is one bad release-asset name from being wrong.
	if strings.HasPrefix(line, manifestVersionPrefix) {
		return "", "", false
	}
	fields := strings.Fields(line)
	if len(fields) != 2 {
		return "", "", false
	}
	return fields[0], filepath.Base(strings.TrimPrefix(fields[1], "*")), true
}

// runInstaller launches the downloaded installer detached, then quits so it can
// replace the running files. Used for the Windows NSIS distribution.
func (s *Service) runInstaller(ctx context.Context, installerPath string) error {
	cmd := exec.Command(installerPath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launching installer: %w", err)
	}
	// Do not Wait: the installer outlives us.
	s.quitApp()
	return nil
}

// AfterUpdateFlag, followed by a process ID, tells a relaunched copy to wait
// for that process to exit before it opens its window (see internal/cli).
const AfterUpdateFlag = "--after-update"

// cleanupLeftoverOld removes the previous executable a Windows self-replace
// leaves beside the new one: minio/selfupdate renames the running file aside
// and cannot delete it while it runs, so it hides it instead, and it lingers
// until the next launch removes it.
func cleanupLeftoverOld() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir, base := filepath.Split(exe)
	_ = os.Remove(exe + ".old")
	_ = os.Remove(filepath.Join(dir, "."+base+".old"))
}

// progressReader wraps a reader and emits throttled "update:progress" events
// (integer percent) as bytes flow through.
type progressReader struct {
	emit     func(name string, data ...interface{})
	reader   io.Reader
	total    int64
	read     int64
	lastEmit int
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.reader.Read(b)
	p.read += int64(n)
	if p.total > 0 {
		pct := int(p.read * 100 / p.total)
		if pct != p.lastEmit && pct >= 0 && pct <= 100 {
			p.lastEmit = pct
			p.emit("update:progress", pct)
		}
	}
	return n, err
}
