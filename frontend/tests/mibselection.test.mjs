// The MIB selection, read by the renderer (utils/mibSelection.js) and by Go for
// the window drawn without the webview (internal/app/mibselection.go): one
// table of cases, which both tests read, so the two windows load the same MIBs.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { enabledMibFiles } from '../src/utils/mibSelection.js';

const table = JSON.parse(readFileSync(
  new URL('../../internal/app/testdata/mibselection.json', import.meta.url), 'utf8'));
let failures = 0;
for (const c of table.cases) {
  try {
    assert.deepEqual(enabledMibFiles(c.paths, table.mibDir, c.onDisk), c.want);
    console.log(`ok   ${c.name}`);
  } catch (e) {
    failures++;
    console.log(`FAIL ${c.name}\n     ${e.message}`);
  }
}
if (failures) {
  console.log(`\n${failures} failed`);
  process.exit(1);
}
console.log('\nmibselection: all passed');
