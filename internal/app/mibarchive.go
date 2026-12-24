package app

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"SnmpLens/pkg/mib"
)

// A ZIP archive handed to the import is read as the folder it would be once
// extracted: a file of it is named by its path under the archive's own name,
// "cisco.zip/v2/CISCO-SMI.my", and imported again by that path through the
// archive (throughArchive). Nothing is extracted: each entry is read in memory
// and faces the gate a file on disk faces, and only a MIB is ever written,
// under the name of the module it declares.
//
// An archive found IN a folder or in another archive is not opened: it is a
// file that is not a MIB, as it was.

const (
	// maxMibArchiveEntries is how many files an archive of MIBs may hold: as
	// many as an added folder is read up to.
	maxMibArchiveEntries = 50_000
	// maxMibArchiveUnpacked is what they may unpack to in all. The whole of
	// netdisco-mibs, 5 278 files, is 286 MB.
	maxMibArchiveUnpacked = 512 << 20
)

// importFile is one file an import was handed: on disk, or in an archive.
type importFile struct {
	// src imports it again: its path, through the archive when one holds it.
	src string
	// rel is what the report calls it, and base its name alone.
	rel, base string
	// size is what it holds, read or not; negative when that is not known.
	size int64
	read func() ([]byte, error)
}

// fileOnDisk is a file of the disk, called rel in the report.
func fileOnDisk(src, rel string) importFile {
	f := importFile{src: src, rel: filepath.ToSlash(rel), base: filepath.Base(src), size: -1,
		read: func() ([]byte, error) { return os.ReadFile(src) }}
	if info, err := os.Stat(src); err == nil {
		f.size = info.Size()
	}
	return f
}

// archiveError is why an archive was not read at all: an ImportError* and a
// sentence.
type archiveError struct {
	reason string
	err    error
}

func (e *archiveError) Error() string { return e.err.Error() }
func (e *archiveError) Unwrap() error { return e.err }

// mibArchive is a ZIP archive being imported.
type mibArchive struct {
	file  *os.File
	files []importFile
}

func (ar *mibArchive) Close() error { return ar.file.Close() }

// openMibArchive lists the files of a ZIP archive, and is nil for a file that
// is not one: an Office document is a ZIP too, and holds no MIB. The whole
// archive is refused when it holds more than an import reads, or is protected
// by a password.
func openMibArchive(src string) (*mibArchive, error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, nil // said by the reading of the file itself
	}
	ar := &mibArchive{file: f}
	files, err := ar.list(src)
	if files == nil || err != nil {
		f.Close()
		return nil, err
	}
	ar.files = files
	return ar, nil
}

func (ar *mibArchive) list(src string) ([]importFile, error) {
	head := make([]byte, 4)
	if _, err := ar.file.ReadAt(head, 0); err != nil {
		return nil, nil
	}
	// An archive's first entry, or the end of one that holds none.
	if !bytes.Equal(head, []byte("PK\x03\x04")) && !bytes.Equal(head, []byte("PK\x05\x06")) {
		return nil, nil
	}
	info, err := ar.file.Stat()
	if err != nil {
		return nil, &archiveError{ImportErrorUnreadable, err}
	}
	entries, err := listArchive(ar.file, info.Size())
	if err != nil {
		return nil, &archiveError{ImportErrorArchive, err}
	}
	if len(entries) > maxMibArchiveEntries {
		return nil, &archiveError{ImportErrorArchiveSize, fmt.Errorf("the archive holds %d files, and an import reads at most %d",
			len(entries), maxMibArchiveEntries)}
	}
	files := make([]importFile, 0, len(entries))
	var unpacked uint64
	for _, e := range entries {
		if e.Name == "[Content_Types].xml" {
			return nil, nil
		}
		if e.Flags&0x1 != 0 {
			return nil, &archiveError{ImportErrorEncrypted, errors.New("the archive is protected by a password")}
		}
		// What each entry declares, which is all archive/zip reads of it.
		if unpacked += e.UncompressedSize64; unpacked > maxMibArchiveUnpacked || e.UncompressedSize64 > maxMibArchiveUnpacked {
			return nil, &archiveError{ImportErrorArchiveSize, fmt.Errorf("the archive unpacks to more than %d MB", maxMibArchiveUnpacked>>20)}
		}
		name := entryPath(e)
		files = append(files, importFile{
			src: filepath.Join(src, filepath.FromSlash(name)), rel: filepath.Base(src) + "/" + name, base: path.Base(name),
			size: int64(e.UncompressedSize64),
			read: func() ([]byte, error) { return readEntry(e, maxImportBytes) },
		})
	}
	return files, nil
}

// entryPath is an entry's path as a file's is written: with "/", which some
// archives made on Windows do not use, inside the archive whatever it says,
// and in UTF-8, since it crosses the bridge and comes back.
func entryPath(e *zip.File) string {
	name := strings.ReplaceAll(strings.ToValidUTF8(e.Name, "\uFFFD"), `\`, "/")
	return strings.TrimPrefix(path.Clean("/"+name), "/")
}

// throughArchive is the file a path names inside an archive: how the import's
// report asks for a version an archive held, "…/pack.zip/1.0/box.mib". The
// archive is the caller's to close.
func throughArchive(p string) (*mibArchive, importFile, bool) {
	for dir := filepath.Dir(p); ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err != nil {
			if dir == filepath.Dir(dir) {
				return nil, importFile{}, false
			}
			continue
		} else if !info.Mode().IsRegular() {
			return nil, importFile{}, false
		}
		ar, err := openMibArchive(dir)
		if ar == nil || err != nil {
			return nil, importFile{}, false
		}
		for _, f := range ar.files {
			if f.src == p {
				return ar, f, true
			}
		}
		ar.Close()
		return nil, importFile{}, false
	}
}

// refused is the result of an archive that was not read.
func (e *archiveError) refused(src string) MibImportResult {
	return MibImportResult{FileName: filepath.Base(src), Source: src, Error: e.Error(), Outcome: ImportOutcomeError, Reason: e.reason}
}

// emptyArchive is the result of an archive that holds no file.
func emptyArchive(src string) MibImportResult {
	return MibImportResult{FileName: filepath.Base(src), Source: src, Error: "the archive is empty",
		Outcome: ImportOutcomeIgnored, Reason: mib.NonMibEmpty}
}
