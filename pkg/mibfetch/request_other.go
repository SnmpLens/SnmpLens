//go:build !js

package mibfetch

import "net/http"

// prepare names SnmpLens to the host. Redirects are refused by the Client's
// CheckRedirect (New).
func prepare(req *http.Request) {
	req.Header.Set("User-Agent", "SnmpLens")
}
