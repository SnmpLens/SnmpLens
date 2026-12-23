package mib

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A folder added in the settings, read with every folder under it.
//
// A collection of MIBs is rarely one folder: there is one per vendor, one per
// version of the SMI, one per release. Only the files at the top were read, so
// such a collection loaded next to nothing (issue #343).
//
// A file is named by its path below the folder, with "/" on every system:
// "cisco/CISCO-SMI.my". What is switched off is kept under that name, and the
// file's own would not do: netdisco-mibs has two files called PriL3mgmt.mib,
// D-Link's and Nortel's, which are two modules. A file at the top has the name
// it always had.

// FolderFile is a MIB of an added folder.
type FolderFile struct {
	// Name is its path below the folder, with "/" on every system.
	Name string
	Path string

	head fileHead
}

// maxFolderEntries is how many files and folders are looked at under one added
// folder, so that a whole disk added by mistake ends. The largest collection
// this was measured on, netdisco-mibs, has 5 379.
var maxFolderEntries = 50_000

// largestMib is the largest file read as a MIB: the largest of the vendors'
// are a few megabytes, and a folder can hold anything.
const largestMib = 16 << 20

// ReadFolder lists the MIBs of dir and of the folders under it, those at the
// top first, then a level at a time: the files that pass the import gate and
// declare a module. Whatever else is there — a PDF, a key — is not listed, as
// the MIB engine is never shown it (library.go).
//
// It enters neither mibDir, the MIB folder, nor what SnmpLens keeps beside it,
// nor another folder of added: each is read on its own, and a file read twice
// would be a module two files declare.
//
// whole is false when there was more than maxFolderEntries to look at: what is
// listed is then what was nearest the top.
func ReadFolder(dir, mibDir string, added []string) (files []FolderFile, whole bool, err error) {
	var apart, entered folderSet
	apart.add(mibDir)
	for _, d := range added {
		apart.add(d)
	}
	var beside folderSet
	beside.add(filepath.Dir(mibDir))

	type folder struct {
		name   string
		linked bool // a link leads to it, or to a folder it is in
	}
	left := maxFolderEntries
	whole = true
	// The links last: a folder that is really under dir keeps the name it has
	// there, whichever link leads to it too.
	queue, links := []folder{{}}, []folder(nil)
	for len(queue)+len(links) > 0 {
		if left == 0 {
			return files, false, nil
		}
		if len(queue) == 0 {
			queue, links = links, nil
		}
		in := queue[0]
		queue = queue[1:]
		at := filepath.Join(dir, filepath.FromSlash(in.name))
		if in.linked {
			// A link to a folder above it never ends.
			if info, err := os.Stat(at); err != nil || apart.has(info) || entered.has(info) {
				continue
			}
		}
		entries, more, err := readDir(at, left)
		if err != nil {
			if in.name == "" {
				return nil, false, err
			}
			continue // not ours to read, or gone since it was listed
		}
		here := entered.add(at)
		left -= len(entries)
		whole = whole && !more
		for _, e := range entries {
			if !listed(e.Name()) {
				continue
			}
			name, path := e.Name(), filepath.Join(at, e.Name())
			if in.name != "" {
				name = in.name + "/" + name
			}
			info, err := e.Info()
			linked := err == nil && !info.IsDir() && !info.Mode().IsRegular()
			if linked {
				// A link, a folder mounted here on Windows, a file OneDrive
				// keeps: what it stands for says which.
				info, err = os.Stat(path)
			}
			switch {
			case err != nil:
			case linked && info.IsDir():
				links = append(links, folder{name, true})
			case info.IsDir():
				// A deleted MIB is in mib-backups, and would be back.
				ours := strings.HasPrefix(e.Name(), "mib-") && here != nil && beside.has(here)
				if !ours && !apart.has(info) {
					queue = append(queue, folder{name, in.linked})
				}
			case readable(info.Mode()) && info.Size() <= largestMib && !neverMib[strings.ToLower(filepath.Ext(name))]:
				if h := heads.of(path, info, readHead); h.mib && h.module != "" {
					files = append(files, FolderFile{Name: name, Path: path, head: h})
				}
			}
		}
	}
	return files, whole, nil
}

// folderSet is folders told apart by what they are: a link, another case or a
// short name spells the path of one another way.
type folderSet []fs.FileInfo

func (s *folderSet) add(path string) fs.FileInfo {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	*s = append(*s, info)
	return info
}

func (s folderSet) has(info fs.FileInfo) bool {
	return slices.ContainsFunc(s, func(i fs.FileInfo) bool { return os.SameFile(i, info) })
}

// readDir reads at most n entries of a folder, by name, and says whether it
// has more.
func readDir(dir string, n int) (entries []fs.DirEntry, more bool, err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	entries, err = f.ReadDir(n + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	if more = len(entries) > n; more {
		entries = entries[:n]
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, more, nil
}

// readable is whether a file of this mode is read as one. A file OneDrive
// keeps is irregular to Go and a file to everybody else; a pipe would be
// waited on for ever.
func readable(mode fs.FileMode) bool { return mode&(fs.ModeType&^fs.ModeIrregular) == 0 }

// neverMib are the extensions of what a folder of documents or a source tree
// holds beside MIBs. The gate refuses such a file for what is in it; it is not
// even opened, since there can be tens of thousands of them, and a photograph
// OneDrive keeps online is downloaded by whoever reads its first byte.
var neverMib = func() map[string]bool {
	out := map[string]bool{}
	for _, ext := range strings.Fields(`
		.pdf .doc .docx .odt .rtf .xls .xlsx .ods .ppt .pptx .odp .vsd .vsdx .epub .pst .ost .eml .msg
		.png .jpg .jpeg .gif .bmp .svg .ico .tif .tiff .webp .heic .psd
		.mp3 .wav .ogg .m4a .mp4 .avi .mkv .mov .webm
		.zip .gz .tgz .bz2 .xz .7z .rar .tar .zst .jar .cab .iso .img .dmg
		.exe .dll .msi .sys .so .dylib .o .a .lib .deb .rpm .apk .class .pyc
		.html .htm .css .js .mjs .ts .tsx .jsx .map .json .xml .yml .yaml .toml .md .rst .csv .sql .db .sqlite
		.c .h .cpp .hpp .cs .java .go .rs .py .pl .pm .rb .php .lua .sh .ps1 .bat .cmd .diff .patch .log`) {
		out[ext] = true
	}
	return out
}()
