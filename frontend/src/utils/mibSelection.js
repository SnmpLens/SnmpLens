/**
 * The files a MIB load is given, from the MIB selection (stores/mibPathsStore.js):
 * every file of the MIB folder, then every file of each added folder, less what
 * was switched off — a file nothing says anything about is on — and a name an
 * earlier folder already gave asked for once, since that file shadows the later
 * one's.
 *
 * Go reads the same document for the window drawn without the webview
 * (internal/app/mibselection.go), and the two are held to one table of cases,
 * internal/app/testdata/mibselection.json, by tests/mibselection.test.mjs and
 * the Go test.
 *
 * @param {{ customPaths?: string[], detectedMibs?: Record<string, string[]>,
 *           enabledMibs?: Record<string, Record<string, any>> }} paths
 * @param {string} mibDir the MIB folder
 * @param {Record<string, string[]>} onDisk what each folder holds now; one it
 *   does not say falls back to the list kept in the document
 * @returns {string[]}
 */
export function enabledMibFiles(paths, mibDir, onDisk) {
  const files = new Set();
  for (const dir of [mibDir, ...(paths.customPaths || [])]) {
    for (const name of onDisk[dir] || paths.detectedMibs?.[dir] || []) {
      if (paths.enabledMibs?.[dir]?.[name] !== false) files.add(name);
    }
  }
  return [...files];
}
