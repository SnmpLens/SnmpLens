package mib

import (
	"slices"
	"strings"

	gm "github.com/gosnmp/gomib/mib"
)

// What the MIB Library (design/mib-library.md) asks of the library and of the
// loaded MIBs about a MODULE: the tree is about objects, and nothing else here
// describes a module as a whole.

// ModuleIdentity is what a loaded module says of itself, and how much it
// defines.
type ModuleIdentity struct {
	// Language is SMIv1 or SMIv2.
	Language     string `json:"language"`
	Organization string `json:"organization,omitempty"`
	ContactInfo  string `json:"contactInfo,omitempty"`
	Description  string `json:"description,omitempty"`
	// LastUpdated is as the module writes it: 199912140000Z, or the short
	// form some vendors use.
	LastUpdated string           `json:"lastUpdated,omitempty"`
	Revisions   []ModuleRevision `json:"revisions,omitempty"`
	// Root is where the module sits in the tree, as ModuleRoot says.
	Root string `json:"root,omitempty"`
	// What it defines: the objects (scalars and columns), the tables, the
	// notifications and the textual conventions.
	Objects       int `json:"objects"`
	Tables        int `json:"tables"`
	Notifications int `json:"notifications"`
	Types         int `json:"types"`
}

// ModuleRevision is one REVISION clause.
type ModuleRevision struct {
	Date        string `json:"date"`
	Description string `json:"description,omitempty"`
}

// ModuleIdentity describes a module the loaded MIBs hold, and says false for
// one they do not.
func (s *Service) ModuleIdentity(module string) (ModuleIdentity, bool) {
	return gomibModuleIdentity(loaded().mib, module)
}

func gomibModuleIdentity(m *gm.Mib, module string) (ModuleIdentity, bool) {
	if m == nil {
		return ModuleIdentity{}, false
	}
	mod := m.Module(module)
	if mod == nil {
		return ModuleIdentity{}, false
	}
	out := ModuleIdentity{
		Language:      mod.Language().String(),
		Organization:  mod.Organization(),
		ContactInfo:   mod.ContactInfo(),
		Description:   mod.Description(),
		LastUpdated:   mod.LastUpdated(),
		Root:          gomibModuleRoot(m, module),
		Tables:        len(mod.Tables()),
		Notifications: len(mod.Notifications()),
		Types:         len(mod.Types()),
	}
	for _, o := range mod.Objects() {
		if k := o.Kind(); k == gm.KindScalar || k == gm.KindColumn {
			out.Objects++
		}
	}
	for _, r := range mod.Revisions() {
		out.Revisions = append(out.Revisions, ModuleRevision{Date: r.Date, Description: r.Description})
	}
	return out, true
}

// ModuleFiles lists, for every module a file of the library declares, the
// files declaring it, in the order the library reads them: the MIB folder's
// first, then each added folder's. The first is not always the one loaded —
// Preferred chooses — and the others are the duplicates.
func (s *Service) ModuleFiles() map[string][]string {
	lib := s.library()
	out := map[string][]string{}
	for _, name := range lib.order {
		if module := declaredModule(lib.files[name]); module != "" {
			out[module] = append(out[module], name)
		}
	}
	return out
}

// ModulesOnPath lists the loaded modules defining a node on an OID's path,
// the deepest first: the module of the node the OID is named after, then the
// modules above it, each once.
func (s *Service) ModulesOnPath(oid string) []string {
	n, _, err := gomibLookup(loaded().mib, strings.TrimPrefix(oid, "."))
	if err != nil {
		return nil
	}
	var out []string
	for ; n != nil; n = n.Parent() {
		if n.Name() == "" || isASN1Root(n) {
			continue
		}
		if mod := n.Module(); mod != nil && !slices.Contains(out, mod.Name()) {
			out = append(out, mod.Name())
		}
	}
	return out
}
