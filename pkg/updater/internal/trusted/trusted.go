// Package trusted is how a test signs releases of its own: pkg/updater/updatertest alone may
// reach it, besides the package it is for, and no program links that one (internal/layering).
package trusted

// InTest are the keys a test trusts beside those of the program, empty anywhere else.
var InTest []string
