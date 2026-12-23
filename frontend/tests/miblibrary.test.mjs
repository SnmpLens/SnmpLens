// The MIB Library's logic in the renderer (utils/mibLibrary.js).

import { readFileSync } from 'node:fs';
import { icons } from '../src/icons.js';
import {
  STATES, STATE_ICONS, LOADED, ERROR, FAILED, OFF, BUILT_IN, INDEX, MISSING,
  libraryQuery, totalOf, mergePage, normaliseFolder, folderKeyOf, switchedOn,
  inTree, actionsFor, fetchable, fetchSummary, importedAmong, toggled, stateOfVerdict, shownFile, fileFolder, isLong, selectedRows, smiDate, missingEntry,
  lackingOffers,
} from '../src/utils/mibLibrary.js';
import { searchLibrary } from '../screenshots/library.js';

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

// The states are Go's, every one of them, and each has an icon that exists.
const goSource = readFileSync(new URL('../../internal/app/miblibrary.go', import.meta.url), 'utf8');
const goStates = [...goSource.matchAll(/^\s*library\w+\s*=\s*"([a-z]+)"$/gm)].map((m) => m[1]);
check('the states are the ones Go answers', goStates.length === 7 && same([...goStates].sort(), [...STATES].sort()),
  `Go ${goStates.join(',')}`);
check('every state has an icon that exists', STATES.every((s) => icons[STATE_ICONS[s]]));

// The query: trimmed, a state Go knows or none, never negative.
const q = libraryQuery({ text: '  CISCO-PROC ', state: 'nonsense', vendor: ' cisco ' }, -3);
check('the query is trimmed and bounded', q.text === 'CISCO-PROC' && q.state === '' && q.vendor === 'cisco'
  && q.offset === 0 && q.limit === 100 && q.index === false && q.source === '');
check('a known state is kept', libraryQuery({ state: FAILED }, 200).state === FAILED);
const withIndex = libraryQuery({ index: 1, source: ' cisco ' });
check('the sources are asked when wanted, one of them when named', withIndex.index === true && withIndex.source === 'cisco');
check('the query carries every field Go reads',
  same(Object.keys(q).sort(), ['index', 'limit', 'offset', 'source', 'state', 'text', 'vendor']));
const queryStruct = /^type MibLibraryQuery struct \{([\s\S]*?)^\}/m.exec(goSource)?.[1] || '';
const goTags = [...queryStruct.matchAll(/json:"([a-z]+)"/g)].map((t) => t[1]);
check('the query names exactly what MibLibraryQuery declares', same([...goTags].sort(), Object.keys(q).sort()),
  goTags.join(','));

check('a verdict leads to the state its files are in', stateOfVerdict('failed') === FAILED && stateOfVerdict('error') === ERROR
  && stateOfVerdict('warning') === LOADED && stateOfVerdict('ok') === LOADED && stateOfVerdict('nonsense') === '');
check('all is the sum of the states', totalOf({ loaded: 3, off: 2, missing: 1 }) === 6 && totalOf(null) === 0);

// Pages: the first replaces, the next appends, a module never twice.
const p1 = { rows: [{ module: 'A' }, { module: 'B' }] };
const p2 = { rows: [{ module: 'B' }, { module: 'C' }] };
const shown = mergePage([], p1, 0);
check('the first page replaces', same(mergePage([{ module: 'Z' }], p1, 0), p1.rows));
check('the next page appends without repeating', same(mergePage(shown, p2, 100).map((r) => r.module), ['A', 'B', 'C']));
check('a page with no rows changes nothing', same(mergePage(shown, null, 100), shown) && same(mergePage(shown, { rows: null }, 0), []));

// Folders: Go's and the settings' are the same folder, written two ways.
check('a separator and a trailing slash do not matter', normaliseFolder('C:\\MIBs\\vendor\\') === 'C:/MIBs/vendor');
check('the root stays the root', normaliseFolder('/') === '/');
const mibFolder = '/home/u/.config/SnmpLens/mibs';
const added = ['/opt/mibs/', 'C:\\Vendor MIBs'];
check('the MIB folder is found', folderKeyOf('/home/u/.config/SnmpLens/mibs', mibFolder, added) === mibFolder);
check('an added folder is found as the settings key it', folderKeyOf('/opt/mibs', mibFolder, added) === '/opt/mibs/');
check('a Windows folder is found whatever its case', folderKeyOf('c:\\vendor mibs', mibFolder, added) === 'C:\\Vendor MIBs');
check('a folder the settings do not hold is none', folderKeyOf('/elsewhere', mibFolder, added) === '' && folderKeyOf('', mibFolder, added) === '');

// Switched on: absent means yes, as the load reads it (stores/mibStore.js).
const enabled = { [mibFolder]: { 'OFF-MIB': false, 'ON-MIB': true } };
check('a file with no entry is on', switchedOn({ file: 'NEW-MIB' }, mibFolder, enabled));
check('a file switched off is off', !switchedOn({ file: 'OFF-MIB' }, mibFolder, enabled));
check('a module with no file is never on', !switchedOn({ module: 'X' }, mibFolder, enabled));

check('loaded, in error and built in are in the tree', [LOADED, ERROR, BUILT_IN].every((s) => inTree({ state: s })));
check('failed, off, index and missing are not', [FAILED, OFF, INDEX, MISSING].every((s) => !inTree({ state: s })));

// Actions: each applies to the modules it can.
const rows = [
  { module: 'A', state: LOADED, file: 'A' },
  { module: 'B', state: ERROR, file: 'b.txt' },
  { module: 'C', state: FAILED, file: 'C' },
  { module: 'D', state: OFF, file: 'D' },
  { module: 'E', state: BUILT_IN },
  { module: 'F', state: MISSING },
  { module: 'G', state: INDEX, copies: [{ source: 'cisco', path: 'v2/G.my' }] },
  { module: 'H', state: INDEX, copies: [] },
];
const all = actionsFor(rows);
check('switching off takes the modules in the load', same(all.switchOff.map((r) => r.module), ['A', 'B', 'C']));
check('switching on takes the modules switched off', same(all.switchOn.map((r) => r.module), ['D']));
check('only modules with a file are exported', same(all.exportable.map((r) => r.module), ['A', 'B', 'C', 'D']));
check('several files are not opened in the editor', all.editor === null);
check('one file is', actionsFor([rows[1], rows[4]]).editor?.module === 'B');
check('nothing selected, nothing to do', same(actionsFor([]), { switchOn: [], switchOff: [], exportable: [], editor: null, fetch: [] }));
check('fetching takes the modules a source holds', same(all.fetch.map((r) => r.module), ['G']));
check('a module of the library, built in or nobody has is not fetched', [...rows.slice(0, 6), rows[7]].every((r) => !fetchable(r)));

// What fetching several modules did.
const fetched = (module, files, extra = {}) => ({ module, result: {
  module, fetched: files.map((f) => ({ module: f, source: 'cisco', path: `v2/${f}.my` })),
  imported: files.map((f) => ({ module: f, outcome: 'imported' })), ...extra } });
const summary = fetchSummary([
  fetched('CISCO-A-MIB', ['CISCO-A-MIB', 'CISCO-SMI'], { missing: ['CISCO-B-MIB', 'GONE-MIB'] }),
  fetched('CISCO-B-MIB', ['CISCO-B-MIB'], { missing: ['GONE-MIB'] }),
  { module: 'CISCO-C-MIB', result: { module: 'CISCO-C-MIB', fetched: [], imported: [],
    problem: { module: 'CISCO-C-MIB', source: 'cisco', path: 'v2/CISCO-C-MIB.my', reason: 'checksum', detail: 'sha256 differs' } } },
  { module: 'CISCO-D-MIB', error: new Error('offline') },
  null,
]);
check('the modules fetched are said', same(summary.done, ['CISCO-A-MIB', 'CISCO-B-MIB']) && summary.files === 3);
check('what a fetch brought is known', same(summary.brought.sort(), ['CISCO-A-MIB', 'CISCO-B-MIB', 'CISCO-SMI']));
check('an import another fetch brought is not missing', same(summary.missing, ['GONE-MIB']));
check('a problem is said, with its module', summary.problems.length === 1 && summary.problems[0].module === 'CISCO-C-MIB'
  && summary.problems[0].reason === 'checksum');
check('an error is said', same(summary.errors, [{ module: 'CISCO-D-MIB', error: 'Error: offline' }]));
check('the imports are read together', summary.imported.length === 3);
check('nothing asked, nothing done', same(fetchSummary(null), { done: [], files: 0, brought: [], problems: [], errors: [], missing: [], imported: [] }));

// What a switch-off takes something from.
check('the modules something imports', same(importedAmong([{ module: 'A', importedBy: 2 }, { module: 'B', importedBy: 0 }, { module: 'C' }]), ['A']));
check('none selected, none', same(importedAmong(null), []));

// Selection.
check('a module is added, then taken out', same(toggled(['A'], 'B'), ['A', 'B']) && same(toggled(['A', 'B'], 'A'), ['B']));
check('the selection on screen, in the order shown', same(selectedRows(rows, ['D', 'A', 'nowhere']).map((r) => r.module), ['A', 'D']));

// Dates, as SMI writes them.
check('a four-digit year', smiDate('202312011230Z') === '2023-12-01 12:30');
check('a two-digit year is the 1900s', smiDate('9912011200Z') === '1999-12-01 12:00');
check('what is not a date is shown as written', smiDate('20190415Z') === '20190415Z' && smiDate('') === '');
check('an impossible date is shown as written', smiDate('202313011200Z') === '202313011200Z');

// The file beside a module: only when it says something.
check('a file named after its module with an extension is not repeated',
  shownFile({ module: 'CISCO-PROCESS-MIB', file: 'CISCO-PROCESS-MIB.my' }) === '' && shownFile({ module: 'IF-MIB', file: 'IF-MIB' }) === '');
check('whatever its case', shownFile({ module: 'ACME-MIB', file: 'acme-mib.txt' }) === '');
check('a file named otherwise is named', shownFile({ module: 'ACME-POE-MIB', file: 'acme-poe.mib' }) === 'acme-poe.mib');
check('a module with no file has none', shownFile({ module: 'RFC-1212' }) === '');
check('the folder a file is in says nothing more of its name',
  shownFile({ module: 'ACME-MIB', file: 'acme/v2/ACME-MIB.my' }) === '' && shownFile({ module: 'ACME-MIB', file: 'acme/base.my' }) === 'acme/base.my');

// The folder to open is the file's own, below the one the settings hold.
check('a file at the top is in the folder itself', fileFolder({ folder: '/opt/mibs', file: 'ACME-MIB' }) === '/opt/mibs');
check('one under it is in its own', fileFolder({ folder: '/opt/mibs', file: 'acme/v2/ACME-MIB.my' }) === '/opt/mibs/acme/v2');
check('no folder, nothing to open', fileFolder({ file: 'ACME-MIB' }) === '' && fileFolder(null) === '');

check('a short text is not folded', !isLong('The MIB module to describe active system processes.'));
check('many lines are', isLong('a\nb\nc\nd\ne\nf\ng'));
check('many characters are', isLong('x'.repeat(500)));

// The roll's entry for a missing module.
const roll = { missing: [{ module: 'VENDOR-SMI', neededBy: [{ file: 'a', symbols: ['x'] }] }] };
check('the roll names a missing module', missingEntry(roll, 'VENDOR-SMI')?.neededBy.length === 1);
check('and nothing else', missingEntry(roll, 'IF-MIB') === null && missingEntry(null, 'X') === null);

// A module found by what it defines (librarySymbols in miblibrary.go): the
// fields the panel reads are the ones Go sends, and it is told by the event Go
// emits when the sources' definitions have been read.
const symbolsGo = readFileSync(new URL('../../internal/app/mibsymbols.go', import.meta.url), 'utf8');
const panel = readFileSync(new URL('../src/MibLibraryPanel.svelte', import.meta.url), 'utf8');
const libraryTags = new Set([...goSource.matchAll(/json:"([A-Za-z]+)/g)].map((m) => m[1]));
for (const field of ['symbol', 'symbols', 'symbolsLacking', 'name', 'oid', 'more']) {
  check(`Go sends ${field}`, libraryTags.has(field));
  check(`the Library reads ${field}`, new RegExp(`\\.${field}\\b`).test(panel));
}
const event = symbolsGo.match(/symbolsChanged = "([^"]+)"/)?.[1];
check('the Library listens to the event Go emits once the definitions are read', !!event && panel.includes(`EventsOn('${event}'`), event);
check('Go says the definitions are being read as the Library expects',
  /state = "reading"/.test(goSource) && panel.includes("symbols === 'reading'") && panel.includes("symbols === 'searched'"));
const minimum = Number(goSource.match(/symbolQueryMin = (\d+)/)?.[1]);
check('a definition is searched from three characters on, in Go', minimum === 3);

// The downloads a search found nothing without.
const offered = lackingOffers(['librenms', 'gone'], [{ id: 'cisco', name: 'Cisco' }, { id: 'librenms', name: 'LibreNMS' }],
  { librenms: 5801665 });
check('each source lacking is offered by its name, with its size',
  same(offered, [{ id: 'librenms', name: 'LibreNMS', mb: 5.5 }, { id: 'gone', name: 'gone', mb: 0 }]));
check('nothing lacking, nothing offered', same(lackingOffers(undefined, null, null), []));

// The demo searches definitions as Go does.
const demo = (query) => searchLibrary({ limit: 50, ...query });
const cpu = demo({ text: '5minrev' });
check('the demo finds a loaded module by a part of what it defines',
  cpu.rows.length === 1 && cpu.rows[0].module === 'CISCO-PROCESS-MIB' && cpu.rows[0].symbol?.name === 'cpmCPUTotal5minRev'
    && cpu.rows[0].symbol.loaded && cpu.symbols === 'searched' && !cpu.symbolsLacking);
check('a module the query names is listed by its name',
  !demo({ text: 'if-mib' }).rows.find((r) => r.module === 'IF-MIB')?.symbol);
const sensor = demo({ text: 'entsensorvalue', index: true });
check('with the sources, by a downloaded definition, the others offered',
  sensor.rows[0]?.module === 'CISCO-ENTITY-SENSOR-MIB' && sensor.rows[0].symbol.name === 'entSensorValue'
    && !sensor.rows[0].symbol.loaded && sensor.symbolsLacking?.length === 3);
check('without the sources, not', demo({ text: 'entsensorvalue' }).total === 0);
check('two characters are not looked for among definitions', demo({ text: 'if' }).symbols === '');
const dynamic = readFileSync(new URL('../screenshots/bridge/dynamic.js', import.meta.url), 'utf8');
check('the demo says what each download costs', /^dynamic\.MibSymbolsOffers = /m.test(dynamic));

if (failures) {
  console.error(`\n${failures} failure(s)`);
  process.exit(1);
}
console.log('\nmiblibrary: all passed');
