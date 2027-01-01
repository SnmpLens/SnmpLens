package mib

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"SnmpLens/pkg/logs"
)

// Node represents a node in the MIB tree.
type Node struct {
	Name        string           `json:"name"`
	Oid         string           `json:"oid"`
	Description string           `json:"description"`
	Children    []*Node          `json:"children"`
	MibType     string           `json:"mibType"`
	Syntax      string           `json:"syntax"`
	Access      string           `json:"access"`
	EnumValues  map[string]int64 `json:"enumValues,omitempty"`

	// Status, Units and Parent are what NodeDetails.svelte renders under
	// "Status", "Units" and "Parent". It had been rendering them since it was
	// written and this struct never carried them, so the three rows were
	// guarded by `{#if}` and never appeared — dead markup nobody could see was
	// dead. Status is the one that matters: SMI marks an object `deprecated`
	// or `obsolete`, and a MIB browser that does not say so lets you build
	// monitoring on something the vendor has withdrawn.
	Status string `json:"status,omitempty"`
	Units  string `json:"units,omitempty"`
	Parent string `json:"parent,omitempty"`

	// Modules are the modules in the tree that define the node: more than one
	// when an object is defined over again, as IF-MIB and RFC1213-MIB both
	// define ifTable. The one the engine prefers is first, the others sorted.
	Modules []string `json:"modules,omitempty"`
	// IsIndex says the column is in its own row's INDEX.
	IsIndex bool `json:"isIndex,omitempty"`
}

// Service handles MIB loading and parsing.
type Service struct {
	path string
	// extra are the folders added beside the MIB folder (library.go).
	mu    sync.Mutex
	extra []string
}

// NewService creates a new MIB service that operates on the given path.
func NewService(mibPath string) *Service {
	return &Service{path: mibPath}
}

// LoadAll loads all MIBs from the service's path and returns the full tree.
func (s *Service) LoadAll() ([]*Node, error) {
	logs.Debugf("Loading all MIBs from: %s", s.path)

	// The same list the UI offers, rather than a second opinion about what a
	// MIB file looks like. This used to require a .mib or .txt suffix, which
	// the bundled standard MIBs do not have — they are extension-less files
	// named after their module — so "load everything" loaded none of them and
	// the tree came back empty with only a line in the log.
	if _, err := os.Stat(s.path); err != nil {
		return nil, fmt.Errorf("could not read MIB directory %s: %v", s.path, err)
	}
	return s.LoadWithDiagnostics(s.library().order).Tree, nil
}

// corePath is the MIB folder the startup path loads the core modules from.
var corePath atomic.Pointer[string]

// InitPath points the startup load at the persistent MIB directory.
//
// gosmi needed its global search path set before anything loaded; gomib reads
// a source it is handed. What stays is the order startup relies on: the core
// modules load from this folder (LoadCore) before the renderer asks for the
// enabled MIBs.
func InitPath(path string) {
	corePath.Store(&path)
}

// LoadCore loads modules BY NAME from the folder InitPath was given, and
// reports which ones failed.
//
// They are the world every reader sees until the renderer asks for the
// enabled MIBs, so OIDs resolve from the first moment the window is up.
func LoadCore(names ...string) map[string]error {
	path := ""
	if p := corePath.Load(); p != nil {
		path = *p
	}
	loadMu.Lock()
	defer loadMu.Unlock()

	src := newLibrarySource(newLibrary(path, nil))
	m, err := gomibLoad(context.Background(), src, names)
	w := newWorld(m, names)
	current.Store(w)

	failed := map[string]error{}
	for _, name := range names {
		if w.mib.Module(name) == nil {
			if err == nil {
				err = fmt.Errorf("module %s is not in %s", name, path)
			}
			failed[name] = err
		}
	}
	return failed
}

// LoadSpecific loads only the specified MIB files from the service's path.
func (s *Service) LoadSpecific(fileNames []string) ([]*Node, error) {
	logs.Debugf("Loading %d specific MIBs from: %s", len(fileNames), s.path)
	return s.LoadWithDiagnostics(fileNames).Tree, nil
}

// MibLoadResult represents the load result for a single MIB file.
type MibLoadResult struct {
	FileName string `json:"fileName"`
	Success  bool   `json:"success"`
	Error    string `json:"error,omitempty"`
	// ModuleName is what the file DECLARES, which is what every IMPORTS clause
	// elsewhere looks for and is not necessarily what the file is called.
	//
	// Without it a caller can list which files loaded and still cannot say
	// which MODULES are resident, which is the question every unsatisfied
	// import is really asking.
	ModuleName string `json:"moduleName,omitempty"`
	// Diagnosis explains a failure: the stage it stopped at, the located
	// problems, the imports it could not satisfy. Present for failures, and for
	// a module that loaded with objects it could not resolve — it re-reads and
	// re-parses the file, which is worth doing once something is already wrong
	// and not on every file of a working directory.
	Diagnosis *LoadDiagnosis `json:"diagnosis,omitempty"`
	// Warnings are what loaded and is not right: a repair the lenient reading
	// made (CodeEscapedQuote, CodeBadDate, CodeImportAlias), or objects that
	// resolved to no type or no OID (CodeNoType, CodeNoOid). "Loaded" used to be
	// green for a module half of whose objects had no type. One per line and
	// kind: two escaped quotes on one line are one thing to fix.
	Warnings []Diagnostic `json:"warnings,omitempty"`
}

// MibLoadResponse wraps the tree and diagnostics for a load operation.
type MibLoadResponse struct {
	Tree        []*Node         `json:"tree"`
	Diagnostics []MibLoadResult `json:"diagnostics"`
}

// LoadWithDiagnostics loads MIBs and returns both the tree and per-file diagnostics.
//
// An empty list means empty. It used to mean "everything in the directory",
// which is the opposite of what the editor reload needs: it passes the ENABLED
// MIBs, and re-enabling every file the user switched off is not a fallback, it
// is a bug. The tab that does want all of them asks for all of them by name —
// see App.LoadMibsWithDiagnostics.
func (s *Service) LoadWithDiagnostics(fileNames []string) MibLoadResponse {
	loadMu.Lock()
	defer loadMu.Unlock()
	logs.Debugf("Loading %d MIBs with diagnostics from: %s", len(fileNames), s.path)

	w, results := s.loadFiles(fileNames)
	current.Store(w)
	if results == nil {
		results = []MibLoadResult{}
	}
	return MibLoadResponse{Tree: w.tree(), Diagnostics: results}
}

// OidDetails contains the translated information for a given OID.
type OidDetails struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Vendor is set when the OID is under enterprises and no loaded MIB names
	// the OID's place below enterprises (vendorOf).
	Vendor string `json:"vendor,omitempty"`
}

// OidInfo contains detailed MIB information for an OID, including enum values.
type OidInfo struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Syntax      string           `json:"syntax,omitempty"`
	EnumValues  map[string]int64 `json:"enumValues,omitempty"`
	// Vendor is set when the OID is under enterprises and no loaded MIB names
	// the OID's place below enterprises (vendorOf).
	Vendor string `json:"vendor,omitempty"`
	// Writing is how its values are written, by its MIB.
	Writing Writing `json:"writing,omitzero"`
}

// Translate takes a raw OID string and returns its translated details if found.
func (s *Service) Translate(oid string) OidDetails {
	return gomibTranslate(loaded().mib, oid)
}

// ResolveOid returns detailed MIB info for a single OID, including enum values.
func (s *Service) ResolveOid(oid string) OidInfo {
	return gomibResolveOid(loaded().mib, oid)
}

// ResolveOids returns detailed MIB info for a batch of OIDs, all from one
// world: a load that lands half way through the batch does not split it.
func (s *Service) ResolveOids(oids []string) map[string]OidInfo {
	m := loaded().mib
	result := make(map[string]OidInfo, len(oids))
	for _, oid := range oids {
		result[oid] = gomibResolveOid(m, oid)
	}
	return result
}

func sortNodes(node *Node) {
	if len(node.Children) > 0 {
		sort.Slice(node.Children, func(i, j int) bool {
			return isOidLess(node.Children[i].Oid, node.Children[j].Oid)
		})
		for _, child := range node.Children {
			sortNodes(child)
		}
	}
}

// ListMibFiles lists the files of the MIB folder, whatever they are: the
// folders in it are not entered, since what SnmpLens writes there is a file at
// its top. A folder added in the settings is read by ReadFolder.
func ListMibFiles(dirPath string) ([]string, error) {
	var mibFiles []string

	if _, err := os.Stat(dirPath); os.IsNotExist(err) {
		return mibFiles, err
	}

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return mibFiles, err
	}

	for _, entry := range entries {
		if !entry.IsDir() && listed(entry.Name()) {
			mibFiles = append(mibFiles, entry.Name())
		}
	}

	return mibFiles, nil
}

// listed is whether a file of this name is looked at in a folder of MIBs, and
// a folder entered.
func listed(name string) bool {
	return name[0] != '.' && name != "README" && name != "LICENSE" && !isTransient(name)
}

// isTransient reports whether a name is an editor or editor-crash artefact
// rather than a MIB.
//
// IF-MIB.bak beside IF-MIB declares the same module: under gosmi, whose module
// map was last-wins, it loaded second and replaced the real one for every
// IMPORTS in the directory, and it would now be a duplicate the real one might
// lose to. The staging file lives outside mibs/; this is the second line of
// defence, and it covers the ones an editor or a backup tool leaves behind too.
func isTransient(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, "~") {
		return true
	}
	for _, suffix := range []string{".tmp", ".bak", ".old", ".orig", ".swp", ".save"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func isOidLess(oid1, oid2 string) bool {
	parts1 := strings.Split(oid1, ".")
	parts2 := strings.Split(oid2, ".")

	for i := 0; i < len(parts1) && i < len(parts2); i++ {
		num1, err1 := strconv.Atoi(parts1[i])
		num2, err2 := strconv.Atoi(parts2[i])

		if err1 != nil || err2 != nil {
			return parts1[i] < parts2[i]
		}
		if num1 != num2 {
			return num1 < num2
		}
	}
	return len(parts1) < len(parts2)
}

// Codes for what a loaded module left unresolved.
const (
	CodeNoType = "no-type"
	CodeNoOid  = "no-oid"
)

// qualityDiagnostics reports the objects that have no type and the definitions
// that have no OID, whichever engine found them.
func qualityDiagnostics(untyped, unplaced []string) []Diagnostic {
	var out []Diagnostic
	if len(untyped) > 0 {
		out = append(out, Diagnostic{
			Severity: SevWarning, Code: CodeNoType, Symbol: fmt.Sprint(len(untyped)),
			Message: fmt.Sprintf("%s no type (%s): their SYNTAX names a type no loaded module defines, so their values are shown raw",
				plural(len(untyped), "object has", "objects have"), listSome(untyped)),
		})
	}
	if len(unplaced) > 0 {
		out = append(out, Diagnostic{
			Severity: SevWarning, Code: CodeNoOid, Symbol: fmt.Sprint(len(unplaced)),
			Message: fmt.Sprintf("%s no OID (%s): they hang from a node no loaded module defines, so they are not in the tree",
				plural(len(unplaced), "definition has", "definitions have"), listSome(unplaced)),
		})
	}
	return out
}

// listSome names the first few of a list and counts the rest.
func listSome(names []string) string {
	const shown = 4
	if len(names) <= shown {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:shown], ", "), len(names)-shown)
}
