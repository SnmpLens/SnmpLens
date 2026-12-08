package mib

// The one place pkg/mib asks gomib to load anything, so the policy SnmpLens
// reads MIBs under, and the boundary a panic does not cross, are decided once.

import (
	"context"
	"errors"
	"fmt"

	"github.com/gosnmp/gomib"
	gm "github.com/gosnmp/gomib/mib"
)

// gomibConfig is gomib's own advice for vendor MIB sets — permissive
// resolution, and failure only on a diagnostic it cannot continue past — with
// its default reporting. A file with an error in it still gives everything
// around the error; what is wrong is reported, file by file, from the
// diagnostics, never by failing the whole load.
func gomibConfig() gm.DiagnosticConfig {
	cfg := gm.DefaultConfig()
	cfg.FailAt = gm.SeverityFatal
	return cfg
}

// errGomibPanic is a load gomib did not survive: a MIB that breaks the engine
// is a failed load for whoever asked, never a closed application.
var errGomibPanic = errors.New("the MIB engine failed")

// gomibLoad loads the named modules, and what they import, from src.
//
// The names are always given, and that is the boundary rather than a
// convenience: without them gomib parses every file of the source in
// goroutines of its own, where no recover of ours can reach a panic, while
// with them it parses, checks and resolves on the caller's goroutine
// (loadModulesByName, gomib v0.13.3-0.20261119144159-7184e8af4c20). Measured on
// 4873 vendor MIBs (netdisco-mibs): the same 4871 modules and the same
// diagnostics either way, in 32 s instead of 18 s. An empty list loads
// nothing, as everywhere else in pkg/mib.
//
// gomib returns ErrDiagnosticThreshold beside a complete *Mib when a
// diagnostic reaches FailAt, and ErrMissingModules when a module asked for
// could not be read from its file. Both are reports — carried by
// m.Diagnostics(), and by the module's absence, which the caller explains file
// by file — so neither is returned as an error here.
func gomibLoad(ctx context.Context, src gomib.Source, modules []string) (m *gm.Mib, err error) {
	defer func() {
		if r := recover(); r != nil {
			m, err = nil, fmt.Errorf("%w: %v", errGomibPanic, r)
		}
	}()
	m, err = gomib.Load(ctx,
		gomib.WithSource(src),
		gomib.WithModules(modules...),
		gomib.WithResolverStrictness(gm.ResolverPermissive),
		gomib.WithDiagnosticConfig(gomibConfig()),
	)
	if m != nil && (errors.Is(err, gomib.ErrDiagnosticThreshold) || errors.Is(err, gomib.ErrMissingModules)) {
		err = nil
	}
	return m, err
}
