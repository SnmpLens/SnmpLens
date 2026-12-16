package mibindex

import "net/http"

// PagesCopy is where a page downloads the index's files from: a copy of the
// last releases on SnmpLens/mib-index's GitHub Pages, each release under its
// tag (.github/workflows/mib-index-pages.yml). GitHub's API answers a page
// from any origin, but a release's files are served from its storage
// (release-assets.githubusercontent.com) without Access-Control-Allow-Origin,
// so the browser hands a page none of their bytes, whichever address names
// them; Pages serves every file to any origin. The files are the releases'
// own, checked against the index's key here as on the desktop.
const PagesCopy = "https://snmplens.github.io/mib-index/"

// assetURL is the copy of a release's file, by the release's tag: the API
// still says which release and which files, the copy serves their bytes.
func assetURL(tag string, a *ReleaseAsset) string { return PagesCopy + tag + "/" + a.Name }

// prepare leaves the User-Agent to the browser: set by a page, it is a header
// no simple request carries, and the browser would first ask the host's leave
// (a CORS preflight), which GitHub Pages does not give.
func prepare(*http.Request) {}
