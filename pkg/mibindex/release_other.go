//go:build !js

package mibindex

import "net/http"

// assetURL is where a release's file is downloaded from: the address its
// release gives. A page reads another (release_js.go).
func assetURL(_ string, a *ReleaseAsset) string { return a.URL }

// prepare names SnmpLens to the host.
func prepare(req *http.Request) { req.Header.Set("User-Agent", "SnmpLens-mibindex") }
