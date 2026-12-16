package tray

// A page has no notification area (design/wasm-demo.md): Start says no icon
// appeared, which is an answer every desktop may give, and the window is never
// hidden for want of one.

// Controller manipulates a running tray icon; in a browser there is none.
type Controller struct{}

// Start installs no icon.
func Start(Options) (*Controller, bool) { return nil, false }

// SetStatus does nothing: there is no icon.
func (c *Controller) SetStatus(string) {}

// SetLabels does nothing: there is no icon.
func (c *Controller) SetLabels(Labels) {}

// Stop does nothing: there is no icon.
func (c *Controller) Stop() {}
