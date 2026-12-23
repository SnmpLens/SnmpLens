package mib

import "strings"

// The name a MIB file is stored under.
//
// gomib finds a module by the name it declares, whatever its file is called,
// so a file's name no longer decides whether anything loads. An import still
// stores a file under its module's name when its own says nothing of it
// (mibimport.go): a folder whose files are named after what they hold is one a
// person can read, and the module is what every IMPORTS clause names.

// moduleExtensions are the suffixes a MIB file named after its module carries.
var moduleExtensions = map[string]bool{"": true, "mib": true, "my": true, "mi2": true, "txt": true}

// namedAfter reports whether file is named after module: the module's name,
// with one of moduleExtensions or none.
func namedAfter(file, module string) bool {
	parts := strings.SplitN(file, ".", 2)
	if parts[0] != module {
		return false
	}
	ext := ""
	if len(parts) > 1 {
		ext = parts[1]
	}
	return moduleExtensions[ext]
}

// NamedAfter reports whether file is named after module.
func NamedAfter(file, module string) bool { return namedAfter(file, module) }

// DeclaredModule is the module a MIB file declares, read from its head.
func DeclaredModule(path string) string {
	h, _ := readHead(path)
	return h.module
}

// FileNameFor is the name a file declaring module is stored under: its own if
// it is named after the module, the module's otherwise, keeping an extension
// a MIB file named after its module carries.
func FileNameFor(module, current string) string {
	if module == "" || namedAfter(current, module) {
		return current
	}
	parts := strings.SplitN(current, ".", 2)
	if len(parts) == 1 {
		return module
	}
	if ext := strings.ToLower(parts[1]); moduleExtensions[ext] {
		return module + "." + ext
	}
	return module + ".mib"
}
