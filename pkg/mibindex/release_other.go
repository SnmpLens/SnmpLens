//go:build !js

package mibindex

// releaseFilesReadable says whether this build can download a release's
// files: everywhere but in a page (release_js.go).
const releaseFilesReadable = true
