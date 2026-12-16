package updater

import (
	"context"
	"errors"
)

// applyBinary has no executable to replace in a browser (design/wasm-demo.md),
// where nothing gets this far: a copy without a version looks for no release.
func (s *Service) applyBinary(context.Context, string) error {
	return errors.New("a browser has no executable to replace")
}

// target is a page's: what replaces a browser's copy is the site, so a
// release is shown and never fetched.
func target() route { return route{mode: applyBrowser} }
