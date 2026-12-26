package mib

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	gm "github.com/gosnmp/gomib/mib"
)

// Why a MIB did not load.
//
// gosmi said "Could not load module at X" for a file that is not there, a
// file that is a PDF, a syntax error on line 412 and an IMPORTS clause naming
// a module nobody has — four problems with four different answers — and
// printed the one message that told them apart instead of returning it.
// gomib reports each problem located, by module, and keeps going; this file
// says which of them stopped a file, and adds what no MIB engine knows: whether
// a file even is a MIB, and what to do about the problem.

// Load stages, in the order a file goes through them.
const (
	StageRead     = "read"     // the bytes could not be obtained
	StageContent  = "content"  // the bytes are not a MIB
	StageParse    = "parse"    // the grammar rejected some of it
	StageImports  = "imports"  // it needs a module that is not here
	StageBuild    = "build"    // the MIB engine read no module from it
	StageSemantic = "semantic" // it loaded, but resolves to nonsense
	StageLoaded   = "loaded"   // it is in the tree
	// StageDuplicate is a file not loaded because another file declaring the
	// same module was: a load holds one module per name.
	StageDuplicate = "duplicate"
)

// LoadDiagnosis explains how far one file got and what stopped it.
type LoadDiagnosis struct {
	FileName string `json:"fileName"`
	// ModuleName is what the file DECLARES, which is what every IMPORTS clause
	// elsewhere will look for — not necessarily what the file is called.
	ModuleName string `json:"moduleName,omitempty"`
	Loaded     bool   `json:"loaded"`
	Stage      string `json:"stage"`
	// Summary is one line saying what stopped it, in a person's words.
	Summary string `json:"summary"`
	// Detail is the underlying message, as the MIB engine gave it.
	Detail string `json:"detail,omitempty"`
	// Diagnostics are located problems: syntax, unknown types, duplicate OIDs.
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
	// Missing lists the imported modules that are not available.
	Missing []MissingModule `json:"missing,omitempty"`
	// Hints are what to do about it.
	Hints []string `json:"hints,omitempty"`
	Bytes int      `json:"bytes"`
}

// Reasons an imported module is unavailable.
const (
	ImportAbsent = "absent" // no file for it anywhere in the MIB directory
	ImportFailed = "failed" // the file is there and has a problem of its own
	// ImportNotLoaded was a file that is fine and simply not loaded. A load
	// reads every import from the whole library, switched off or not, as
	// gosmi did, so it no longer arises; the renderer still names it.
	ImportNotLoaded = "notloaded"
)

// MissingModule is one entry of an IMPORTS clause that cannot be satisfied.
type MissingModule struct {
	Module  string   `json:"module"`
	Symbols []string `json:"symbols,omitempty"`
	Reason  string   `json:"reason"`
	// Cause is the missing module's own failure, when it has one. This is how
	// a chain gets reported at its root rather than at its symptom.
	Cause string `json:"cause,omitempty"`
}

// Diagnose explains one file, whether or not it loads.
//
// A file the loaded MIBs hold is explained from them, as the load saw it. Any
// other — switched off, just imported, or a module another file holds — is
// loaded alone, with the library around it, into a world of its own that
// nothing else reads: a gomib load changes nothing it was not handed to, so
// explaining a file no longer risks loading it for everyone, which is why the
// diagnosis under gosmi could only read.
func (s *Service) Diagnose(fileName string) LoadDiagnosis {
	src := newLibrarySource(s.library())
	d := s.diagnoseIn(fileName, loaded(), src)
	if d.Loaded || d.ModuleName == "" || d.Stage == StageRead || d.Stage == StageContent {
		return d
	}
	src.choose(d.ModuleName, []string{fileName})
	m, err := gomibLoad(context.Background(), src, []string{d.ModuleName})
	if m == nil {
		d.Stage, d.Summary = StageBuild, "the MIB engine failed on this file"
		if err != nil {
			d.Detail = err.Error()
		}
		return d
	}
	alone := s.diagnoseIn(fileName, newWorld(m, []string{d.ModuleName}), src)
	alone.Loaded = false
	if alone.Stage == StageLoaded {
		alone.Summary = "it loads, and is not loaded now: it is switched off"
		if other, ok := s.holderOf(d.ModuleName); ok && other != fileName {
			alone.Summary = fmt.Sprintf("it loads, and is not loaded now: %s, which also declares %s, is loaded instead", other, d.ModuleName)
		}
	}
	return alone
}

// holderOf is the file the loaded MIBs took module from.
func (s *Service) holderOf(module string) (string, bool) {
	mod := loaded().mib.Module(module)
	if mod == nil {
		return "", false
	}
	name := fileOfPath(s.library(), mod.SourcePath())
	return name, name != ""
}

// diagnoseIn explains fileName as the world w made of it, the file's library
// being src.
func (s *Service) diagnoseIn(fileName string, w *world, src *librarySource) LoadDiagnosis {
	return s.diagnoseVisiting(fileName, w, src, map[string]bool{})
}

func (s *Service) diagnoseVisiting(fileName string, w *world, src *librarySource, visiting map[string]bool) LoadDiagnosis {
	d := LoadDiagnosis{FileName: fileName, Stage: StageRead}

	path, err := s.resolve(src.lib, fileName)
	if err != nil {
		d.Summary = err.Error()
		return d
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		d.Summary = readFailureSummary(path, err)
		d.Detail = err.Error()
		return d
	}
	d.Bytes = len(raw)

	// --- is this a MIB at all? ---
	d.Stage = StageContent
	if summary, hint, bad := describeNonMib(raw); bad {
		d.Summary = summary
		if hint != "" {
			d.Hints = append(d.Hints, hint)
		}
		return d
	}

	// What the loader reads: decoded, then read leniently (loader.go).
	content, _, _ := DecodeSource(raw)
	d.ModuleName = moduleNameOf(content)
	if d.ModuleName == "" {
		d.ModuleName = src.declared[fileName]
	}
	repaired := repairSource(content)
	d.Diagnostics = append(d.Diagnostics, repaired.Fixes...)

	d.Stage = StageParse
	if d.ModuleName == "" {
		d.Summary = "no module definition was found: a MIB begins with `MODULE-NAME DEFINITIONS ::= BEGIN`"
		return d
	}
	if err := unreadText(repaired.Text); err != nil {
		at := repaired.original(err.Line, err.Column)
		d.Detail = err.Error()
		d.Summary = fmt.Sprintf("line %d, column %d: %s", err.Line, at, err.Message)
		d.Diagnostics = append(d.Diagnostics, Diagnostic{Line: err.Line, Column: at, Severity: SevError, Code: CodeSyntax, Message: err.Message})
		return d
	}
	mod := w.mib.Module(d.ModuleName)
	d.Loaded = w.holds(d.ModuleName, path)
	if mod != nil && mod.SourcePath() != path {
		other := fileOfPath(src.lib, mod.SourcePath())
		d.Stage = StageDuplicate
		d.Summary = fmt.Sprintf("%s is also declared by %s, which was loaded instead", d.ModuleName, other)
		if other == "" {
			d.Summary = fmt.Sprintf("%s is built into SnmpLens, which loads its own copy instead", d.ModuleName)
		}
		return d
	}

	// What gomib said about the module, worst first: what does not parse,
	// what it imports from nowhere, and the rest.
	var syntax, other []gm.Diagnostic
	for _, gd := range w.diagnosticsOf(d.ModuleName) {
		if !gd.Severity.AtLeast(gm.SeverityError) {
			continue
		}
		switch {
		case isSyntaxCode(gd.Code):
			syntax = append(syntax, gd)
		case gd.Code == gomibImportModuleNotFound || gd.Code == gomibImportNotFound:
		default:
			other = append(other, gd)
		}
	}
	for _, gd := range syntax {
		d.Diagnostics = append(d.Diagnostics, fromGomib(gd))
	}
	for _, gd := range other {
		d.Diagnostics = append(d.Diagnostics, fromGomib(gd))
	}
	if len(syntax) > 0 {
		first := syntax[0]
		d.Detail = first.String()
		d.Summary = fmt.Sprintf("syntax error at line %d, column %d: %s", first.Line, first.Column, first.Message)
		if hint := excerpt(content, first.Line, first.Column); hint != "" {
			d.Hints = append(d.Hints, hint)
		}
	}

	if !d.Loaded {
		if d.Summary == "" {
			d.Stage = StageBuild
			d.Summary = fmt.Sprintf("the MIB engine read no module %s from the file", d.ModuleName)
		}
		return d
	}
	if len(syntax) > 0 {
		d.Summary += "; the rest of the file loaded"
		return d
	}

	// --- imports ---
	d.Missing = s.missingImports(mod, w, src, visiting)
	if len(d.Missing) > 0 {
		d.Stage = StageImports
		d.Summary = summariseMissing(d.Missing)
		d.Hints = append(d.Hints, "put the missing module in the MIB directory; SnmpLens finds it by the name it declares, whatever the file is called")
		// The unresolved references that follow are the SYMPTOM, so the
		// missing module stays the headline — replacing it with "3 unresolved
		// references" would report the consequence and hide the one thing
		// worth acting on.
		if len(other) > 0 {
			d.Summary += fmt.Sprintf("; %s could not be resolved as a result",
				plural(len(other), "reference", "references"))
		}
		return d
	}

	if len(other) > 0 {
		d.Stage = StageSemantic
		d.Detail = other[0].String()
		d.Summary = fmt.Sprintf("the module loaded with %s; %s",
			plural(len(other), "error", "errors"), other[0].Message)
		// A loop of OIDs is the cause of everything else under it: what hangs
		// from a definition in the loop has no OID either. gosmi recursed
		// through such a pair until the stack ended; gomib loads it and says
		// where the loop is.
		for _, gd := range other {
			if gd.Code == gomibOidRecursive {
				d.Detail = gd.String()
				d.Summary = fmt.Sprintf("its OIDs form a cycle (%s); %s not placed as a result",
					gd.Message, plural(len(other)-1, "definition is", "definitions are"))
				d.Hints = append(d.Hints, "break the loop: a definition cannot take its OID from one that takes its own from it")
				break
			}
		}
		return d
	}

	d.Stage = StageLoaded
	d.Summary = "loaded"
	if len(repaired.Fixes) > 0 {
		d.Summary = fmt.Sprintf("loaded, with %s that other MIB tools would refuse",
			plural(len(repaired.Fixes), "mistake", "mistakes"))
	}
	return d
}

// gomib's codes for an import it could not resolve: from a module it has not,
// and of a name the module it has does not define.
const (
	gomibImportModuleNotFound = "import-module-not-found"
	gomibImportNotFound       = "import-not-found"
	// gomibOidRecursive is gomib's code for an OID defined through itself.
	gomibOidRecursive = "oid-recursive"
)

// fromGomib is one of gomib's diagnostics as the rest of SnmpLens reads them.
func fromGomib(gd gm.Diagnostic) Diagnostic {
	d := Diagnostic{Line: gd.Line, Column: gd.Column, Severity: SevError, Code: gd.Code, Message: gd.Message}
	switch {
	case isSyntaxCode(gd.Code):
		d.Code = CodeSyntax
	case gd.Code == "type-unknown":
		d.Code = CodeUnknownType
		d.Symbol = quotedAt(gd.Message, 1)
	case gd.Code == gomibOidOrphan:
		d.Code = CodeUnknownParent
		d.Symbol = quotedAt(gd.Message, 0)
	}
	return d
}

// quotedAt is the n-th quoted string of a message, or "".
func quotedAt(msg string, n int) string {
	for i := 0; ; i++ {
		at := strings.IndexByte(msg, '"')
		if at < 0 {
			return ""
		}
		q, err := strconv.QuotedPrefix(msg[at:])
		if err != nil {
			return ""
		}
		if i == n {
			s, _ := strconv.Unquote(q)
			return s
		}
		msg = msg[at+len(q):]
	}
}

// missingImports reports the modules mod imports that the world has not, with
// the symbols taken from each.
//
// The symbols matter: "CISCO-SMI is missing" is a fact, and "CISCO-SMI is
// missing, which is where ciscoMgmt comes from" is the same fact with the
// reason this file needs it.
func (s *Service) missingImports(mod *gm.Module, w *world, src *librarySource, visiting map[string]bool) []MissingModule {
	unresolved := w.report(mod.Name()).unresolved
	var out []MissingModule
	for _, imp := range mod.Imports() {
		from := w.mib.Module(imp.Module)
		forwarded := from != nil && isSuccessorModule(from.SourcePath())
		// A file gomib could not parse at all still comes out as a module
		// defining nothing, which is a module this one cannot import from.
		had := from != nil && w.holds(imp.Module, from.SourcePath())
		if had && !forwarded {
			continue
		}
		var symbols []string
		for _, sym := range imp.Symbols {
			if !had || unresolved[sym.Name] {
				symbols = append(symbols, sym.Name)
			}
		}
		if forwarded {
			// SnmpLens reads these from the modules that replaced this one
			// (implicit.go); only what it does not is missing.
			symbols, _ = notConverted(imp.Module, symbols)
			if len(symbols) == 0 {
				continue
			}
		}
		sort.Strings(symbols)
		entry := MissingModule{Module: imp.Module, Symbols: symbols, Reason: ImportAbsent}
		if file, present := src.chosen[imp.Module]; present {
			// The file is here and the MIB engine read no module from it: a
			// problem of its own, reported at its root.
			entry.Reason = ImportFailed
			if !visiting[imp.Module] {
				visiting[imp.Module] = true
				entry.Cause = s.diagnoseVisiting(file, w, src, visiting).Summary
			}
		}
		out = append(out, entry)
	}
	return out
}

// resolve locates a file of the library, or one the MIB folder holds and a
// load never asks for.
//
// Through SafeMibPath like everything else that takes a name: monitoring.db,
// service.json and the secret store all sit one directory above mibs/.
func (s *Service) resolve(lib *library, fileName string) (string, error) {
	path, ok := lib.path(fileName)
	if !ok {
		var err error
		if path, err = SafeMibPath(s.path, fileName); err != nil {
			return "", fmt.Errorf("%s is not in the MIB directory", fileName)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%s is not in the MIB directory", fileName)
		}
		return "", fmt.Errorf("%s cannot be opened: %v", fileName, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory, not a MIB file", fileName)
	}
	return path, nil
}

func readFailureSummary(path string, err error) string {
	switch {
	case os.IsPermission(err):
		return fmt.Sprintf("%s cannot be read: permission denied", filepath.Base(path))
	case os.IsNotExist(err):
		return fmt.Sprintf("%s is not in the MIB directory", filepath.Base(path))
	}
	return fmt.Sprintf("%s cannot be read: %v", filepath.Base(path), err)
}

// describeNonMib recognises the files people actually drop in by mistake.
//
// A downloaded MIB is very often the HTML page around it, a PDF of the
// specification, or a zip nobody extracted. All three reached gosmi as "could
// not load module", which sent people looking for a syntax error in a file
// that is not text; they are named here before the engine sees them.
func describeNonMib(raw []byte) (summary, hint string, bad bool) {
	_, summary, hint, bad = classifyNonMib(raw)
	return summary, hint, bad
}

// Kinds of file that are not a MIB, for an interface that groups them rather
// than repeating one sentence per file: an archive dropped whole holds dozens.
const (
	NonMibEmpty         = "empty"
	NonMibPDF           = "pdf"
	NonMibArchive       = "archive"
	NonMibHTML          = "html"
	NonMibUTF16         = "utf16"
	NonMibBinary        = "binary"
	NonMibNoDefinitions = "nodefinitions"
)

func classifyNonMib(raw []byte) (kind, summary, hint string, bad bool) {
	if len(raw) == 0 {
		return NonMibEmpty, "the file is empty", "", true
	}
	switch {
	case bytes.HasPrefix(raw, []byte("%PDF-")):
		return NonMibPDF, "this is a PDF, not a MIB", "MIBs are plain text; extract the module from the document, or download the .mib file", true
	case bytes.HasPrefix(raw, []byte("PK\x03\x04")):
		// A .docx or an .xlsx is a zip too, and is not a MIB for the same reason.
		return NonMibArchive, "this is a zip archive, not a MIB", "extract it and import the MIB files inside", true
	case bytes.HasPrefix(raw, []byte{0x1f, 0x8b}):
		return NonMibArchive, "this is a gzip archive, not a MIB", "extract it and import the MIB files inside", true
	}

	head := raw
	if len(head) > 4096 {
		head = head[:4096]
	}
	lower := strings.ToLower(string(head))
	if strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<html") {
		return NonMibHTML, "this is an HTML page, not a MIB",
			"the download returned the web page around the file; use the raw or download link", true
	}
	if bytes.IndexByte(head, 0) >= 0 {
		// UTF-16 is the one binary-looking encoding a MIB is plausibly in.
		if bytes.HasPrefix(raw, []byte{0xff, 0xfe}) || bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
			return NonMibUTF16, "the file is UTF-16 encoded", "save it as UTF-8 or ASCII; MIB parsers do not accept UTF-16", true
		}
		return NonMibBinary, "the file is binary, not text", "", true
	}
	// Not UTF-8 is not "not a MIB": a vendor MIB in Windows-1252 loads, and
	// DecodeSource reads it. What is refused is bytes that are not TEXT in any
	// encoding — control characters a text file does not hold.
	if controlRatio(head) > 0.01 {
		return NonMibBinary, "the file is binary, not text", "", true
	}
	if !strings.Contains(strings.ToUpper(string(head)), "DEFINITIONS") {
		return NonMibNoDefinitions, noDefinitionsSummary,
			"a MIB begins with `MODULE-NAME DEFINITIONS ::= BEGIN`; this file may be a fragment or a different format", true
	}
	return "", "", "", false
}

// noDefinitionsSummary is named because ImportRejection has to tell that answer
// apart from the others: it is the only one describeNonMib reaches by looking
// at a WINDOW rather than at the bytes themselves.
const noDefinitionsSummary = "no DEFINITIONS clause was found near the start of the file"

// ImportRejection says why a file must not be copied into the MIB directory,
// or reports that it may be.
//
// This is a security boundary as much as a usability one. ImportMibFiles reads
// any absolute path the renderer names and copies it in; MibEditorRead then
// hands the content back. Those two calls together are an arbitrary-file-read
// primitive over the bridge, and the only thing standing between them is what
// is allowed to land in the directory. A private key, a password file, a
// browser profile: none of them are a MIB, and none of them get in.
//
// It does NOT try to decide whether a MIB is VALID — a MIB with a syntax error
// is exactly what the diagnosis feature exists for, and refusing those would
// remove the reason someone imports a broken file in the first place.
//
// The DEFINITIONS check is re-run over the WHOLE file rather than
// describeNonMib's first 4 KiB. That window is right for a diagnosis and too
// strict for a gate: vendor MIBs routinely carry a licence header longer than
// that, and refusing a real MIB is a worse failure here than accepting a text
// file that happens to contain the word.
func ImportRejection(raw []byte) (summary, hint string, reject bool) {
	_, summary, hint, reject = ClassifyImport(raw)
	return summary, hint, reject
}

// ClassifyImport is ImportRejection with the kind of file refused (NonMib*).
func ClassifyImport(raw []byte) (kind, summary, hint string, reject bool) {
	k, s, h, bad := classifyNonMib(raw)
	if !bad {
		return "", "", "", false
	}
	if k == NonMibNoDefinitions && strings.Contains(strings.ToUpper(string(raw)), "DEFINITIONS") {
		return "", "", "", false
	}
	return k, s, h, true
}

// controlRatio is the share of bytes that are control characters no text file
// holds: everything below a space except tab, line feed, form feed and
// carriage return.
func controlRatio(b []byte) float64 {
	if len(b) == 0 {
		return 0
	}
	n := 0
	for _, c := range b {
		if c < 0x20 && c != 0x09 && c != 0x0A && c != 0x0C && c != 0x0D {
			n++
		}
	}
	return float64(n) / float64(len(b))
}

// moduleNameOf finds the module name without a full parse: the word before
// DEFINITIONS, past the object identifier a module may carry
// (`FOO-MIB { iso 3 6 1 } DEFINITIONS`), on the same line or an earlier one,
// and first on its line, as every module header is written.
//
// It was read on the line of DEFINITIONS alone, and a module named on the line
// above — twelve files of Cisco's and IEEE's in netdisco-mibs — declared
// nothing. Under gosmi that cost little, since a file was loaded by its path
// and found by its file name; the library indexes files by the module they
// declare, so such a file was not a module at all.
//
// And DEFINITIONS is followed by "::=", past the way ASN.1 may say types are
// tagged: "The definitions are in the folder beside" names no module, and
// neither does the first "Definitions" of an RFC, whose module is further down.
func moduleNameOf(content string) string {
	var before []headerToken
	name := "" // before a DEFINITIONS, until what follows it is read
	for line := range strings.SplitSeq(content, "\n") {
		for i, text := range headerTokens(stripComment(line)) {
			switch word := strings.ToUpper(text); {
			case word == "DEFINITIONS":
				name = nameBefore(before)
			case name != "" && strings.HasPrefix(word, "::="):
				return name
			case !headerTags[word]:
				name = ""
			}
			before = append(before, headerToken{text: text, first: i == 0})
		}
	}
	return ""
}

// headerTags are the words that may stand between DEFINITIONS and "::=".
var headerTags = map[string]bool{
	"EXPLICIT": true, "IMPLICIT": true, "AUTOMATIC": true, "TAGS": true, "EXTENSIBILITY": true, "IMPLIED": true,
}

type headerToken struct {
	text  string
	first bool // the first token of its line
}

// headerTokens splits a line into words, braces, and runs of anything else.
func headerTokens(line string) []string {
	var out []string
	for i := 0; i < len(line); {
		c := line[i]
		j := i + 1
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i = j
			continue
		case c == '{' || c == '}':
		case isWordByte(c):
			for j < len(line) && isWordByte(line[j]) {
				j++
			}
		default:
			for j < len(line) && !isWordByte(line[j]) && !strings.ContainsRune(" \t\r\f{}", rune(line[j])) {
				j++
			}
		}
		out = append(out, line[i:j])
		i = j
	}
	return out
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

// nameBefore is the module name the tokens before DEFINITIONS end with, or
// nothing when they end with something that cannot be one.
func nameBefore(toks []headerToken) string {
	i := len(toks) - 1
	if i >= 0 && toks[i].text == "}" {
		for depth := 0; i >= 0; i-- {
			if toks[i].text == "}" {
				depth++
			} else if toks[i].text == "{" {
				if depth--; depth == 0 {
					break
				}
			}
		}
		i--
	}
	if i < 0 || !toks[i].first {
		return ""
	}
	if c := toks[i].text[0]; c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
		return toks[i].text
	}
	return ""
}

func stripComment(line string) string {
	if i := strings.Index(line, "--"); i >= 0 {
		return line[:i]
	}
	return line
}

// moduleBase is the file name without its extension: the module a file is
// named after, when it is.
func moduleBase(fileName string) string {
	base := filepath.Base(fileName)
	if i := strings.Index(base, "."); i > 0 {
		return base[:i]
	}
	return base
}

func summariseMissing(missing []MissingModule) string {
	names := make([]string, 0, len(missing))
	for _, m := range missing {
		names = append(names, m.Module)
	}
	if len(missing) == 1 {
		m := missing[0]
		switch m.Reason {
		case ImportAbsent:
			return fmt.Sprintf("it imports %s, which is not in the MIB directory", m.Module)
		case ImportFailed:
			return fmt.Sprintf("it imports %s, which is present and does not load", m.Module)
		}
		return fmt.Sprintf("it imports %s, which is present but not loaded — it may be disabled", m.Module)
	}
	return fmt.Sprintf("it imports %d modules that are unavailable: %s",
		len(missing), strings.Join(names, ", "))
}

// excerpt shows the offending line with a caret under the column, which is the
// difference between "line 412" and seeing what is wrong on line 412.
// excerptWidth is how much of the offending line to show.
const excerptWidth = 160

func excerpt(content string, line, column int) string {
	lines := strings.Split(content, "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	text := strings.ReplaceAll(lines[line-1], "\t", " ")

	if column < 1 || column > len(text)+1 {
		if len(text) > excerptWidth {
			text = text[:excerptWidth] + "…"
		}
		return text
	}

	// Around the column, not from the start of the line. Truncating at a fixed
	// width from column 1 drops the reported position entirely on a long vendor
	// line, and the caret was then omitted — leaving an excerpt that does not
	// contain the thing it is an excerpt of.
	caret := column - 1
	if len(text) > excerptWidth {
		start := 0
		if caret > excerptWidth/2 {
			start = caret - excerptWidth/2
		}
		end := start + excerptWidth
		if end > len(text) {
			end = len(text)
			start = end - excerptWidth
		}
		prefix, suffix := "", ""
		if start > 0 {
			prefix = "…"
		}
		if end < len(text) {
			suffix = "…"
		}
		caret = caret - start + len([]rune(prefix))
		text = prefix + text[start:end] + suffix
	}
	return text + "\n" + strings.Repeat(" ", caret) + "^"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// SafeMibPath maps a file name to a path inside dir, refusing anything that is
// not the name of a file directly in it.
//
// One implementation, shared with the editor's bridge methods: these read and
// write, and monitoring.db, service.json and the secret store all sit one
// directory above mibs/. Two copies of a containment check are two chances to
// fix only one of them.
//
// A path is refused, where its last element used to be taken: "cisco/CISCO-SMI"
// is a file of an added folder (LibraryFile.Name), and the file of the MIB
// folder called CISCO-SMI is another one, which nothing asked to write or
// delete.
func SafeMibPath(dir, name string) (string, error) {
	clean := strings.TrimSpace(name)
	if clean == "" || clean == "." || clean != filepath.Base(clean) {
		return "", fmt.Errorf("invalid MIB file name %q", name)
	}
	full := filepath.Join(dir, clean)
	// Belt and braces: the check above should make this impossible, but it is
	// cheap and the consequence of being wrong is writing outside the folder.
	if filepath.Dir(full) != filepath.Clean(dir) {
		return "", fmt.Errorf("refusing a MIB path outside the MIB directory: %q", name)
	}
	return full, nil
}
