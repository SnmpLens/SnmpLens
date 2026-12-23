package mib

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"time"
)

// Several texts declaring one module, and which one to keep.
//
// gosmi holds ONE module per name, and two files declaring the same one used
// to load one after the other: the second silently replaced the first, so which
// definition the tree showed depended on how the files sorted. An archive can
// carry one folder per release of a module, with the same file name in each,
// and an import of it used to keep whichever was written last.
//
// The rule, in order: a text that parses beats one that does not, since a
// module that cannot load answers nothing; then the newest by LAST-UPDATED or
// latest REVISION; then the caller's own order, which is the tie-break it knows
// best (the shallower folder for an import, the folder added first for the
// library). LAST-UPDATED is left unchanged between releases often
// enough that the tie is common, which is why the callers' order matters:
// sorted with NaturalLess, folders "1.9" and "1.10" put the later one first.

// Candidate is one text declaring a module.
type Candidate struct {
	Name    string
	Content string
}

// candidateInfo is what the rule looks at.
type candidateInfo struct {
	parses bool
	date   time.Time
}

func inspectCandidate(content string) candidateInfo {
	p := prepare(content)
	info := candidateInfo{parses: p.err == nil}
	if p.module != nil {
		info.date = revisionOf(p)
	}
	return info
}

// revisionOf is the most recent date a module states about itself.
func revisionOf(p prepared) time.Time {
	var latest time.Time
	if p.module == nil || p.module.Identity == nil {
		return latest
	}
	for _, d := range p.module.Identity.Dates {
		if t := smiDate(d); t.After(latest) {
			latest = t
		}
	}
	return latest
}

// smiDate reads YYMMDDHHMMZ or YYYYMMDDHHMMZ, and zero for anything else. A
// two-digit year is read as Go reads one, 69 to 99 in the 1900s and 00 to 68
// in the 2000s, as gosmi's parser did.
func smiDate(s string) time.Time {
	layout := "200601021504Z"
	if len(s) == 11 {
		layout = "0601021504Z"
	}
	t, _ := time.Parse(layout, s)
	return t
}

// Why a version was not the one kept.
const (
	LostIdentical  = "identical"  // the same text as the one kept
	LostUnparsable = "unparsable" // it does not parse, and the one kept does
	LostOlder      = "older"      // the one kept states a later date
	LostUndecided  = "undecided"  // nothing in the files decides; the caller's order did
)

// Lost says why one version was not kept: a code for an interface, and a
// sentence finishing "… was kept instead because" for a log or a load result.
type Lost struct {
	Code string
	Why  string
}

// Preferred picks which candidate to keep, and says for every other one why it
// was not. The entry for the one kept is empty.
func Preferred(cands []Candidate) (int, []Lost) {
	return prefer(len(cands),
		func(i, j int) bool { return cands[i].Content == cands[j].Content },
		func(i int) candidateInfo { return inspectCandidate(cands[i].Content) })
}

// preferredFile is Preferred for files, by what is remembered of each. The
// library is asked which file is the module at every question about it, and a
// folder with a folder in it per release holds copies by the thousand: read
// and parsed again each time, they are seconds.
func preferredFile(paths []string) (int, []Lost) {
	return prefer(len(paths),
		func(i, j int) bool { return textSums.read(paths[i], textSum) == textSums.read(paths[j], textSum) },
		func(i int) candidateInfo { return inspections.read(paths[i], inspectFile) })
}

var (
	textSums    fileCache[[sha256.Size]byte]
	inspections fileCache[candidateInfo]
)

func textSum(path string) (sum [sha256.Size]byte, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return sum, err
	}
	content, _, _ := DecodeSource(raw)
	return sha256.Sum256([]byte(content)), nil
}

func inspectFile(path string) (candidateInfo, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return candidateInfo{}, err
	}
	content, _, _ := DecodeSource(raw)
	return inspectCandidate(content), nil
}

// prefer is the rule itself, over n texts.
func prefer(n int, same func(i, j int) bool, inspect func(i int) candidateInfo) (int, []Lost) {
	if n == 0 {
		return -1, nil
	}
	reasons := make([]Lost, n)
	identical := true
	for i := 1; i < n && identical; i++ {
		identical = same(0, i)
	}
	if identical {
		for i := 1; i < n; i++ {
			reasons[i] = Lost{LostIdentical, "the files are identical"}
		}
		return 0, reasons
	}

	infos := make([]candidateInfo, n)
	for i := range infos {
		infos[i] = inspect(i)
	}

	best := 0
	for i := 1; i < n; i++ {
		a, b := infos[i], infos[best]
		switch {
		case a.parses != b.parses:
			if a.parses {
				best = i
			}
		case a.date.After(b.date):
			best = i
		}
	}

	won := infos[best]
	date := won.date.Format("2006-01-02")
	for i, info := range infos {
		switch {
		case i == best:
		case same(i, best):
			reasons[i] = Lost{LostIdentical, "the files are identical"}
		case won.parses && !info.parses:
			reasons[i] = Lost{LostUnparsable, "this one does not parse"}
		case won.date.After(info.date):
			reasons[i] = Lost{LostOlder, fmt.Sprintf("it is newer (last updated %s)", date)}
		default:
			// Not decided by anything in the files.
			reasons[i] = Lost{LostUndecided, "nothing in the files says which is newer, and it comes first"}
		}
	}
	return best, reasons
}

// NaturalLess orders names with their numbers compared as numbers, so a
// folder "1.10" sorts after "1.9" rather than before it.
func NaturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := digitRun(a), digitRun(b)
		if da > 0 && db > 0 {
			na := strings.TrimLeft(a[:da], "0")
			nb := strings.TrimLeft(b[:db], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digitRun(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// RevisionDate is the most recent date a module's text states about itself:
// its LAST-UPDATED or latest REVISION. Zero for an SMIv1 module, which states
// none, or a text that does not parse far enough to say.
func RevisionDate(content string) time.Time {
	return revisionOf(prepare(content))
}
