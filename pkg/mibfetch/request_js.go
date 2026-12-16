package mibfetch

import "net/http"

// prepare, in a page, leaves the User-Agent to the browser. A page that sets
// one sends a header no simple request carries, so the browser first asks the
// host's leave (a CORS preflight), and raw.githubusercontent.com answers that
// with 403: every fetch failed in Firefox, while Chrome drops the header and
// never asks.
//
// And it refuses redirects itself: the page's fetch follows them before the
// Client sees an answer, so CheckRedirect never would.
func prepare(req *http.Request) {
	req.Header.Set("js.fetch:redirect", "error")
}
