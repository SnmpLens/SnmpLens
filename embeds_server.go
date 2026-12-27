//go:build serveronly

package main

import "embed"

// What the network's tools find is said to an AI agent in the window's sentences, in English
// (internal/worded).
//
//go:embed frontend/src/i18n/en.json
var locales embed.FS
