package simulator

import (
	"embed"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// The models that come with SnmpLens and are files: read as anybody's are, by
// the same code and held to the same checks. A device that is added is a file
// here, and no Go.

//go:embed devices/*.json
var shippedFiles embed.FS

// shipped are the shipped files' models, read the first time a device is asked
// for. One that does not read is a mistake of this repository's, which a test
// finds: it ends the program here rather than going missing.
var shipped = sync.OnceValue(func() []model {
	entries, err := shippedFiles.ReadDir("devices")
	if err != nil {
		panic(err)
	}
	var out []model
	for _, e := range entries {
		raw, err := shippedFiles.ReadFile("devices/" + e.Name())
		if err != nil {
			panic(err)
		}
		c, err := ParseCustomModel(raw)
		if err != nil {
			panic(fmt.Sprintf("simulator: %s: %v", e.Name(), err))
		}
		m := c.m
		m.ID, m.Custom = c.Slug(), false
		out = append(out, m)
	}
	return out
})

// builtin are every model that comes with SnmpLens.
func builtin() []model { return slices.Concat(models, shipped()) }

// ShippedModel is the file a model that comes with SnmpLens is made of, and
// false for one that is none.
func ShippedModel(id string) ([]byte, bool) {
	if !customIDPattern.MatchString(id) || strings.HasPrefix(id, CustomModelPrefix) {
		return nil, false
	}
	raw, err := shippedFiles.ReadFile("devices/" + id + ".json")
	return raw, err == nil
}
