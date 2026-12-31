// The identifiers a request to a target is sent with, resolved by the renderer
// (utils/targets.js) and by Go for the window drawn without the webview
// (internal/app/targets.go): one table of cases, which both tests read, so the
// two windows ask a device with the same identifiers.
import assert from 'node:assert/strict';
import * as esbuild from 'esbuild';
import { readFileSync, writeFileSync, mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

// Bundled, because targets.js imports as Vite resolves: without extensions.
const dir = mkdtempSync(join(tmpdir(), 'snmplens-effective-'));
const src = (f) => new URL(`../src/utils/${f}`, import.meta.url).pathname.replace(/^[/]([A-Za-z]:)/, '$1');
writeFileSync(join(dir, 'entry.js'), `
export { getEffectiveSettings, withPlaces } from ${JSON.stringify(src('targets.js'))};
export { normaliseProfiles } from ${JSON.stringify(src('credentialProfiles.js'))};
export { buildTestRequest } from ${JSON.stringify(src('snmpParams.js'))};
`);
// What the modules reach for when they load: the bridge and localStorage, as
// profiles.test.mjs stubs them.
writeFileSync(join(dir, 'stub.js'), `
export const SettingsKeyStatus = async () => ({ backend: 'test', available: true, hasKey: false });
export const SettingsSeal = async (v) => v;
export const SettingsOpen = async (v) => v;
export const SettingsAdoptKey = async () => {};
export const SettingsForgetKey = async () => {};
export const EventsOn = () => {};
`);
const out = join(dir, 'bundle.mjs');
await esbuild.build({
  entryPoints: [join(dir, 'entry.js')], bundle: true, format: 'esm', outfile: out, platform: 'node', logLevel: 'silent',
  plugins: [{
    name: 'alias',
    setup(b) {
      b.onResolve({ filter: /wailsjs[/](go[/]app[/]App|runtime[/]runtime)$/ }, () => ({ path: join(dir, 'stub.js') }));
    },
  }],
});
const mem = new Map();
globalThis.localStorage = {
  getItem: (k) => (mem.has(k) ? mem.get(k) : null),
  setItem: (k, v) => mem.set(k, String(v)),
  removeItem: (k) => mem.delete(k),
};
globalThis.window = { addEventListener() {}, matchMedia: () => ({ matches: false, addEventListener() {} }) };
if (!globalThis.navigator) {
  Object.defineProperty(globalThis, 'navigator', { value: { language: 'en' }, configurable: true });
}
const { getEffectiveSettings, withPlaces, normaliseProfiles, buildTestRequest } = await import(pathToFileURL(out).href);

const table = JSON.parse(readFileSync(
  new URL('../../internal/app/testdata/effective.json', import.meta.url), 'utf8'));
// The store normalises the profiles as it loads them.
const settings = { ...table.base, credentialProfiles: normaliseProfiles(table.base.credentialProfiles) };
let failures = 0;
for (const c of table.cases) {
  try {
    const eff = getEffectiveSettings(settings, c.address);
    assert.deepEqual(
      { request: buildTestRequest(eff, c.address), retries: eff.retries, ref: eff.credentialRef },
      c.want,
    );
    console.log(`ok   ${c.name}`);
  } catch (e) {
    failures++;
    console.log(`FAIL ${c.name}\n     ${e.message}`);
  }
}
// Where the targets are is the native window's: this one carries it with a
// target given another address, and drops it with one removed.
try {
  const places = { targetLocations: { a: { site: 'HQ' }, b: { room: '2' } } };
  assert.deepEqual(withPlaces(places, { a: 'c' }), { targetLocations: { b: { room: '2' }, c: { site: 'HQ' } } });
  assert.deepEqual(withPlaces(places, { a: null, x: null }), { targetLocations: { b: { room: '2' } } });
  assert.deepEqual(withPlaces(places, { x: 'b' }), places);
  assert.deepEqual(withPlaces({}, { a: 'c' }), {});
  assert.deepEqual(withPlaces({ ...places, targetAssets: { a: 'INV-1' }, targetSince: { a: { from: 'hand' } } }, { a: 'c' }),
    { targetLocations: { b: { room: '2' }, c: { site: 'HQ' } }, targetAssets: { c: 'INV-1' }, targetSince: { c: { from: 'hand' } } });
  assert.deepEqual(places.targetLocations.a, { site: 'HQ' });
  console.log('ok   a target keeps its place through this window');
} catch (e) {
  failures++;
  console.log(`FAIL a target keeps its place through this window\n     ${e.message}`);
}
if (failures) {
  console.log(`\n${failures} failed`);
  process.exit(1);
}
console.log('\neffective: all passed');
