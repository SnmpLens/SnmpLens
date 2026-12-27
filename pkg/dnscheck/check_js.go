package dnscheck

import "context"

// Check answers ErrBrowser in a browser.
func Check(context.Context, Request, func(Report)) (Report, error) { return Report{}, ErrBrowser }

// saying is what only whoever asks compares.
type saying struct{}

var _, _ = Answer{}.said, Hop{}.said
