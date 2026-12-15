/**
 * The files a MIB load is given, from the MIB selection (stores/mibPathsStore.js):
 * every file of the MIB folder as it is on disk, then every file last found in
 * each added folder, less what was switched off — a file nothing says anything
 * about is on — and a name the MIB folder already gave asked for once, since
 * that file shadows the added folder's copy.
 *
 * Go reads the same document for the window drawn without the webview
 * (internal/app/mibselection.go), and the two are held to one table of cases,
 * internal/app/testdata/mibselection.json, by tests/mibselection.test.mjs and
 * the Go test.
 *
 * @param {{ customPaths?: string[], detectedMibs?: Record<string, string[]>,
 *           enabledMibs?: Record<string, Record<string, any>> }} paths
 * @param {string} mibDir the MIB folder
 * @param {string[] | null} onDisk the MIB folder listed now; null falls back to
 *   the list kept in the document
 * @returns {string[]}
 */
export function enabledMibFiles(paths, mibDir, onDisk) {
  const detected = paths.detectedMibs || {};
  const enabled = paths.enabledMibs || {};
  const off = (dir, name) => enabled[dir]?.[name] === false;
  const files = [];
  for (const name of onDisk || detected[mibDir] || []) {
    if (!off(mibDir, name)) files.push(name);
  }
  for (const dir of paths.customPaths || []) {
    for (const name of detected[dir] || []) {
      if (!off(dir, name) && !files.includes(name)) files.push(name);
    }
  }
  return files;
}
