// The sources of MIBs the person asks (settings/MibSources.svelte), kept by
// the renderer and given to Go with every question (MibSourcePrefs,
// internal/app/mibsources.go).
//
// What fails in silence here: an order the settings show that Go does not
// read the same way — the list says Cisco first and the finder offers
// pysnmp's copy; a field the component reads that Go does not send, which
// shows an empty list; and preferences a backup leaves behind.
import { readFileSync } from 'node:fs';

import { normalisePrefs, orderedSources, setSourceOn, moveSource, askedCount, symbolsView } from '../src/utils/mibSources.js';

const root = new URL('../../', import.meta.url);
const read = (path) => readFileSync(new URL(path, root), 'utf8');

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};
const ids = (rows) => rows.map((s) => s.id + (s.on ? '' : '(off)')).join(' ');

const sources = ['cisco', 'netdisco', 'librenms', 'pysnmp'].map((id) => ({ id, name: id }));

// Absent means asked, in the index's order: Go's MibSourcePrefs.asked.
check('nothing stored asks every source in the index\'s order',
  ids(orderedSources(sources, null)) === 'cisco netdisco librenms pysnmp');
check('what is stored is made safe to read',
  JSON.stringify(normalisePrefs({ order: ['a', 3, 'a', ''], off: 'x' })) === '{"order":["a"],"off":[]}');
// The same case as TestTheSourcesAskedFollowThePreferences, so the two halves agree.
check('named first, the rest after, an unknown ID ignored',
  ids(orderedSources(sources, { order: ['pysnmp', 'gone', 'librenms', 'pysnmp'] })) === 'pysnmp librenms cisco netdisco');
check('a source switched off stays in its place, off',
  ids(orderedSources(sources, { order: ['pysnmp'], off: ['cisco', 'pysnmp'] })) === 'pysnmp(off) cisco(off) netdisco librenms');
check('the asked count leaves out what is off', askedCount(sources, { off: ['cisco', 'pysnmp'] }) === 2);
check('every source off asks none', askedCount(sources, { off: sources.map((s) => s.id) }) === 0);

let prefs = setSourceOn(null, 'cisco', false);
check('switching off writes it', prefs.off.join() === 'cisco');
prefs = setSourceOn(prefs, 'cisco', true);
check('switching on removes it', prefs.off.length === 0);

prefs = moveSource(null, sources, 'librenms', -1);
check('moving up writes the whole order', prefs.order.join() === 'cisco,librenms,netdisco,pysnmp');
check('the first cannot go higher', moveSource(prefs, sources, 'cisco', -1).order.join() === prefs.order.join());
check('the last cannot go lower', moveSource(prefs, sources, 'pysnmp', 1).order.join() === prefs.order.join());
check('moving keeps what is off', moveSource({ off: ['netdisco'] }, sources, 'pysnmp', -1).off.join() === 'netdisco');

// The JSON Go sends is the JSON the component reads, and the other way round.
const go = read('internal/app/mibsources.go');
const tags = new Set([...go.matchAll(/json:"([A-Za-z]+)/g)].map((m) => m[1]));
for (const field of ['order', 'off']) {
  check(`Go reads the preferences' ${field}`, tags.has(field));
}
const component = read('frontend/src/settings/MibSources.svelte');
for (const [field, where] of [['built', component], ['origin', component], ['embeddedBuilt', component],
  ['problem', component], ['sources', component], ['updated', component], ['latest', component],
  ['name', component], ['repo', component], ['url', component], ['licence', component], ['commit', component], ['modules', component]]) {
  check(`Go sends ${field}`, tags.has(field));
  check(`the settings read ${field}`, new RegExp(`\\.${field}\\b`).test(where));
}
// Where a file of the MIB folder came from is shown in the Library.
const library = read('frontend/src/MibLibraryPanel.svelte') + read('frontend/src/miblibrary/ModuleDetail.svelte');
for (const field of ['file', 'sourceName', 'path']) {
  check(`Go sends an origin's ${field}`, tags.has(field));
  check(`the Library reads an origin's ${field}`, new RegExp(`\\.${field}\\b`).test(library));
}

// The finder gives the preferences with every question it asks.
const finder = read('frontend/src/mib/MibFinder.svelte');
check('every search and fetch is given the preferences',
  (finder.match(/MibIndex(Find|Fetch)\([^)]*get\(mibSources\)\)/g) || []).length === 3);

// A backup carries them, under the key the store keeps them in.
const store = read('frontend/src/stores/mibSources.js');
const key = store.match(/MIB_SOURCES_KEY = '([^']+)'/)?.[1];
check('the store names its key', !!key, key);
// backupState.js imports the crypto module, which needs a bundler to load under
// node; its list of keys is read as text.
const carried = read('frontend/src/utils/backupState.js').match(/export const CARRIED = \{([^}]*)\}/)?.[1] || '';
check('a backup carries the preferences', new RegExp(`\\b${key}: 'object'`).test(carried), carried.trim().split('\n').length + ' keys');

// Each source's object names: Go decides the state, the settings read it.
const view = (state) => JSON.stringify(symbolsView(state));
check('names never downloaded can be downloaded and not removed',
  view({ state: 'absent' }) === '{"kind":"absent","mb":0,"canDownload":true,"canRemove":false}');
check('names kept for the index answering are not downloaded again',
  view({ state: 'kept', size: 8333311 }) === '{"kind":"kept","mb":7.9,"canDownload":false,"canRemove":true}');
check('names kept from an older index can be downloaded again', symbolsView({ state: 'kept', older: true }).canDownload);
check('names set aside can be removed or downloaded again',
  symbolsView({ state: 'setAside' }).canRemove && symbolsView({ state: 'setAside' }).canDownload);
check('a release without names offers to try again, and nothing to remove',
  symbolsView({ state: 'unpublished' }).canDownload && !symbolsView({ state: 'unpublished' }).canRemove);
check('a state this renderer does not know reads as absent', symbolsView({ state: 'later' }).kind === 'absent');

const symbolsGo = read('internal/app/mibsymbols.go');
const symbolsTags = new Set([...symbolsGo.matchAll(/json:"([A-Za-z]+)/g)].map((m) => m[1]));
const states = [...symbolsGo.matchAll(/^\s*symbols[A-Z]\w* = "(\w+)"/gm)].map((m) => m[1]);
check('Go names the four states', states.join() === 'absent,kept,setAside,unpublished', states.join());
const util = read('frontend/src/utils/mibSources.js');
for (const state of states) {
  check(`the settings know the state ${state}`, util.includes(`'${state}'`));
}
for (const field of ['source', 'state', 'built', 'older', 'size', 'modules', 'symbols', 'problem']) {
  check(`Go sends the names' ${field}`, symbolsTags.has(field));
  check(`the settings read the names' ${field}`, new RegExp(`\\.${field}\\b`).test(component + util));
}

// The demo has no network and no configuration directory.
const dynamic = read('frontend/screenshots/bridge/dynamic.js');
check('the demo refuses an index update', /^\s*MibIndexUpdate:\s*'/m.test(dynamic));
check('the demo refuses downloading names', /^\s*MibSymbolsFetch:\s*'/m.test(dynamic));
check('the demo refuses removing names', /^\s*MibSymbolsRemove:\s*'/m.test(dynamic));

process.exit(failures ? 1 : 0);
