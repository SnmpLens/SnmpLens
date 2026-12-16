package mibindex

// releaseFilesReadable is false in a page. GitHub's API answers a page from
// any origin, but a release's files are served from its storage
// (release-assets.githubusercontent.com) without Access-Control-Allow-Origin,
// so the browser hands a page none of their bytes, whichever address names
// them: measured, "Failed to fetch" in Chrome and Firefox alike.
const releaseFilesReadable = false
