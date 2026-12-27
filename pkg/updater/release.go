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
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

// Source is where a release comes from: GitHub, the one file that is carried to where
// there is no network (bundle.go), or the server of a team. None of them is believed:
// what they give is held to the signed list, by the keys this program has in it.
type Source interface {
	// Latest is the release it has to give.
	Latest(ctx context.Context) (Release, error)
	// Open reads one of its files, and says how long it is, -1 when that is not known.
	Open(ctx context.Context, name string) (io.ReadCloser, int64, error)
}

// Release is what a source says of one.
type Release struct {
	Version string
	// Files are the names of what there is of it.
	Files []string
	// Notes say what is new, as Markdown, URL is its page and PublishedAt when it was: ""
	// where the source does not know.
	Notes, URL, PublishedAt string
}

const (
	// ListFile is the signed list of a release: its version, and the SHA-256 of each of its
	// files (.github/workflows/release.yml).
	ListFile = "SnmpLens-checksums.txt"
	// SignatureFile is what signs it.
	SignatureFile = ListFile + ".sig"
	// NotesFile says what is new in it.
	NotesFile = "SnmpLens-notes.md"

	// mostList bounds what is read of either.
	mostList = 1 << 20
)

// List is the signed list of a release, whose signature was checked.
type List struct {
	Version string
	// raw is the list as it was signed, and signature what signs it.
	raw, signature []byte
	names          []string
}

// releaseFile is what a file of a release is called, and so never a path.
var releaseFile = regexp.MustCompile(`^SnmpLens-[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ReadList reads the list of a release, once its signature is known to be good.
func ReadList(raw, signature []byte) (*List, error) {
	if signatureEnforced() {
		if err := VerifySignature(raw, signature); err != nil {
			return nil, err
		}
	}
	return parseList(raw, signature)
}

// parseList reads a list as it is, whoever wrote it.
func parseList(raw, signature []byte) (*List, error) {
	version, err := listVersion(raw)
	if err != nil {
		return nil, err
	}
	if !semver.IsValid(version) {
		return nil, fmt.Errorf("the list of the release is of %.40q, which is no version", version)
	}
	l := &List{Version: version, raw: raw, signature: signature}
	lines := bufio.NewScanner(bytes.NewReader(raw))
	for lines.Scan() {
		if _, name, ok := listLine(lines.Text()); ok && releaseFile.MatchString(name) {
			l.names = append(l.names, name)
		}
	}
	return l, lines.Err()
}

// Names are the files of the release.
func (l *List) Names() []string { return l.names }

// Sum is the SHA-256 of one of them.
func (l *List) Sum(name string) (string, error) { return parseChecksum(l.raw, name) }

// listOf reads the signed list of a source, which must be that of a version, or of
// whichever it is with "".
func listOf(ctx context.Context, src Source, version string) (*List, error) {
	raw, err := readSmall(ctx, src, ListFile)
	if err != nil {
		return nil, fmt.Errorf("the list of the release cannot be read: %w", err)
	}
	var signature []byte
	if signatureEnforced() {
		if signature, err = readSmall(ctx, src, SignatureFile); err != nil {
			return nil, fmt.Errorf("the signature of the release cannot be read, and one without it is refused: %w", err)
		}
	}
	l, err := ReadList(raw, signature)
	if err != nil {
		return nil, err
	}
	// After the signature: what an unsigned list says of its version is worth nothing.
	if version != "" {
		if err := checkManifestVersion(raw, version); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// Describe reads what a source says of a release that has these files, and believes the
// signed list alone.
func Describe(ctx context.Context, src Source, files []string) (Release, error) {
	list, err := listOf(ctx, src, "")
	if err != nil {
		return Release{}, err
	}
	r := Release{Version: list.Version}
	for _, name := range list.names {
		if slices.Contains(files, name) {
			r.Files = append(r.Files, name)
		}
	}
	if slices.Contains(r.Files, NotesFile) {
		if raw, err := readSmall(ctx, src, NotesFile); err == nil {
			r.Notes = list.notes(raw)
		}
	}
	return r, nil
}

// notes are what a source gives as those of the release, "" when they are not.
func (l *List) notes(raw []byte) string {
	want, err := l.Sum(NotesFile)
	if got := sha256.Sum256(raw); err != nil || !strings.EqualFold(want, hex.EncodeToString(got[:])) {
		return ""
	}
	return string(raw)
}

func readSmall(ctx context.Context, src Source, name string) ([]byte, error) {
	f, _, err := src.Open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readAtMost(f, name)
}

func readAtMost(r io.Reader, name string) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, mostList+1))
	if err == nil && len(raw) > mostList {
		err = fmt.Errorf("%s is too long", name)
	}
	return raw, err
}

// ErrNoPackage is a release that has nothing for this computer.
var ErrNoPackage = errors.New("the release has no package for this computer")

// Newer says whether a version comes after another. One that is no version, as that of a
// program somebody built, never does.
func Newer(version, than string) bool { return isNewer(than, version) }

// SameVersion says whether two texts name one version.
func SameVersion(a, b string) bool {
	return strings.EqualFold(normalizeVersion(a), normalizeVersion(b))
}
