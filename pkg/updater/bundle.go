package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// BundleFile is a whole release in one file, for where there is no network and for a server,
// which updates itself and its windows with it. It holds the signed list first, then the
// files of it that carried says.
const BundleFile = "SnmpLens-offline.tar.gz"

// carried says that a file of a release is in its bundle: all but the archives that hold the
// same program as a file that is there.
func carried(name string) bool {
	return !slices.Contains([]string{"SnmpLens-windows-amd64-portable.zip", "SnmpLens-macos-universal.zip", "SnmpLens-linux-amd64.tar.gz"}, name)
}

// mostOfFile bounds a file of one: what is longer is none of ours, whatever its name.
const mostOfFile = 1 << 30

// WriteBundle writes the bundle of the release whose files are in dir. Whether its list is
// signed by one of our keys is for whoever reads it (ReadBundle): a dry run has none.
func WriteBundle(to io.Writer, dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, ListFile))
	if err != nil {
		return err
	}
	list, err := parseList(raw, nil)
	if err != nil {
		return err
	}
	zipped := gzip.NewWriter(to)
	all := tar.NewWriter(zipped)
	names := []string{ListFile, SignatureFile}
	if slices.Contains(list.names, NotesFile) {
		names = append(names, NotesFile) // read of a file that is not read to its end
	}
	for _, name := range list.names {
		if carried(name) && name != NotesFile {
			names = append(names, name)
		}
	}
	for _, name := range names {
		sum, err := addFile(all, dir, name)
		if err != nil {
			return err
		}
		if want, err := list.Sum(name); name != ListFile && name != SignatureFile && (err != nil || !strings.EqualFold(want, sum)) {
			return fmt.Errorf("%s is not the one the list names", name)
		}
	}
	return errors.Join(all.Close(), zipped.Close())
}

func addFile(to *tar.Writer, dir, name string) (sum string, err error) {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if err := to.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: fi.Size(), ModTime: fi.ModTime().Truncate(time.Second)}); err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(to, h), f)
	return hex.EncodeToString(h.Sum(nil)), err
}

// Bundle is one that is read, a file after the other.
type Bundle struct {
	*List
	all *tar.Reader
	// at is the file being read, and left what there is of it.
	at   string
	left int64
	sum  hash.Hash
}

// ErrNotBundle is a file that is something else.
var ErrNotBundle = errors.New("this is not " + BundleFile + ", the file of a release that has everything in it")

// ReadBundle begins to read one, and gives nothing of it before its list is known to be ours.
func ReadBundle(from io.Reader) (*Bundle, error) {
	zipped, err := gzip.NewReader(from)
	if err != nil {
		return nil, ErrNotBundle
	}
	all := tar.NewReader(zipped)
	var head [2][]byte
	for i, name := range []string{ListFile, SignatureFile} {
		h, err := all.Next()
		if err != nil || h.Name != name {
			return nil, ErrNotBundle
		}
		if head[i], err = readAtMost(all, name); err != nil {
			return nil, damaged(err)
		}
	}
	list, err := ReadList(head[0], head[1])
	if err != nil {
		return nil, err
	}
	return &Bundle{List: list, all: all}, nil
}

// Next is the next file, io.EOF after the last one. What was not read of the one before is
// passed over.
func (b *Bundle) Next() (name string, size int64, err error) {
	h, err := b.all.Next()
	if err != nil {
		return "", 0, err
	}
	if _, err := b.Sum(h.Name); err != nil || h.Typeflag != tar.TypeReg || !releaseFile.MatchString(h.Name) {
		return "", 0, fmt.Errorf("it holds %.80q, which its signed list does not have", h.Name)
	}
	if h.Size > mostOfFile {
		return "", 0, fmt.Errorf("%s is too long", h.Name)
	}
	b.at, b.left, b.sum = h.Name, h.Size, sha256.New()
	return h.Name, h.Size, nil
}

// Read reads the file, and fails at its end if it is not the one that was signed.
func (b *Bundle) Read(p []byte) (int, error) {
	n, err := b.all.Read(p)
	b.sum.Write(p[:n])
	b.left -= int64(n)
	if err == io.EOF && b.left == 0 {
		want, serr := b.Sum(b.at)
		if serr != nil {
			return n, serr
		}
		if got := hex.EncodeToString(b.sum.Sum(nil)); !strings.EqualFold(got, want) {
			return n, fmt.Errorf("%s is damaged: its SHA-256 is %s, and %s in the signed list", b.at, got, want)
		}
	}
	return n, err
}

// Each gives take every file of it, one after the other, to read whole or not at all.
func (b *Bundle) Each(ctx context.Context, take func(name string, size int64, from io.Reader) error) error {
	for {
		name, size, err := b.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err == nil {
			err = take(name, size, until{ctx, b})
		}
		if err != nil {
			return damaged(err)
		}
	}
}

// Whole reads all of it, and says what it holds.
func (b *Bundle) Whole(ctx context.Context) (all []File, err error) {
	err = b.Each(ctx, func(name string, size int64, from io.Reader) error {
		all = append(all, File{Name: name, Size: size})
		_, err := io.Copy(io.Discard, from)
		return err
	})
	return all, err
}

// damaged says what an end that comes too early means.
func damaged(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, gzip.ErrChecksum) || errors.Is(err, gzip.ErrHeader) {
		return fmt.Errorf("the file is damaged, or was not copied to its end: %w", err)
	}
	return err
}

// File is one of a release's.
type File struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// WriteWhole writes a file under its name once all of it was read, and so once what gives it
// has said that it is what was signed.
func WriteWhole(path string, from io.Reader) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".snmplens-*")
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = errors.Join(os.Chmod(f.Name(), 0o644), os.Rename(f.Name(), path))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// until is what is read for as long as nobody stops it.
type until struct {
	ctx context.Context
	io.Reader
}

func (u until) Read(p []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.Reader.Read(p)
}

// folder is a source whose files are in a directory.
type folder string

func (d folder) Latest(ctx context.Context) (Release, error) {
	there, err := os.ReadDir(string(d))
	if err != nil {
		return Release{}, err
	}
	var files []string
	for _, f := range there {
		files = append(files, f.Name())
	}
	return Describe(ctx, d, files)
}

func (d folder) Open(_ context.Context, name string) (io.ReadCloser, int64, error) {
	if !releaseFile.MatchString(name) {
		return nil, 0, os.ErrNotExist
	}
	f, err := os.Open(filepath.Join(string(d), name))
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

// WriteList writes the signed list of a release beside its files.
func (l *List) WriteList(dir string) error {
	return errors.Join(WriteWhole(filepath.Join(dir, SignatureFile), bytes.NewReader(l.signature)),
		WriteWhole(filepath.Join(dir, ListFile), bytes.NewReader(l.raw)))
}

// ForWindows says that a file of a release is for a window: all but what a server is
// installed from.
func ForWindows(name string) bool {
	return !strings.Contains(name, "-server") && !strings.HasSuffix(name, ".yaml")
}

// IsPackage says that a file for the windows is one to install, and not what goes with it.
func IsPackage(name string) bool {
	return ForWindows(name) && name != ListFile && name != ListFile+".sig" && name != NotesFile
}

// Folder is the source of a release whose files are in a directory.
func Folder(dir string) Source { return folder(dir) }

// Carried is the source of a release in the one file it is carried in.
func Carried(path string) Source { return &carriedIn{path: path} }

type carriedIn struct{ path string }

// Latest reads its head alone: a bundle has what its list says, which is found when it is
// opened if it has not.
func (c *carriedIn) Latest(context.Context) (Release, error) {
	f, b, err := c.open()
	if err != nil {
		return Release{}, err
	}
	defer f.Close()
	r := Release{Version: b.Version, Files: slices.DeleteFunc(slices.Clone(b.names), func(name string) bool { return !carried(name) })}
	// The notes come first of the files.
	if name, _, err := b.Next(); err == nil && name == NotesFile {
		if raw, err := readAtMost(b, name); err == nil {
			r.Notes = string(raw)
		}
	}
	return r, nil
}

func (c *carriedIn) open() (*os.File, *Bundle, error) {
	f, err := os.Open(c.path)
	if err != nil {
		return nil, nil, err
	}
	b, err := ReadBundle(f)
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, b, nil
}

func (c *carriedIn) Open(_ context.Context, name string) (io.ReadCloser, int64, error) {
	f, b, err := c.open()
	if err != nil {
		return nil, 0, err
	}
	for _, head := range []struct {
		name string
		raw  []byte
	}{{ListFile, b.raw}, {SignatureFile, b.signature}} {
		if name == head.name {
			f.Close()
			return io.NopCloser(strings.NewReader(string(head.raw))), int64(len(head.raw)), nil
		}
	}
	for {
		at, size, err := b.Next()
		if err != nil {
			f.Close()
			if errors.Is(err, io.EOF) {
				err = fmt.Errorf("%s has no %s", filepath.Base(c.path), name)
			}
			return nil, 0, damaged(err)
		}
		if at == name {
			return struct {
				io.Reader
				io.Closer
			}{b, f}, size, nil
		}
	}
}
