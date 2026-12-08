// The MIB finder (mib/MibFinder.svelte): which module defines an OID, from the
// index Go reads (internal/app/mibworkshop.go), and fetching it.
//
// Three things here fail in silence. A field the component reads that Go does
// not send is undefined, and the finder shows an empty list — which is also
// what it shows when no source defines the OID. A reason Go gives a failed
// fetch that no locale names renders as the key itself. And a fetch the demo
// answered with a fixture would tell a visitor that files were downloaded.
import { readFileSync } from 'node:fs';

import { namedShortOfAnObject, depthOf, fetchOutcome, problemKey, PROBLEM_REASONS } from '../src/utils/mibFinder.js';

const root = new URL('../../', import.meta.url);
const read = (path) => readFileSync(new URL(path, root), 'utf8');

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

// Where the question is offered: an OID the loaded MIBs name short of an object.
check('details not there yet offer nothing', namedShortOfAnObject(undefined) === false);
check('an OID named after a node is offered the finder', namedShortOfAnObject({ name: 'enterprises', vendor: 'Cisco Systems' }));
check('an instance of a known object is not', !namedShortOfAnObject({ name: 'sysDescr', syntax: 'DisplayString' }));

// What a fetch achieved.
check('depth of an OID', depthOf('.1.3.6.1.4.1') === 6 && depthOf('1.3') === 2 && depthOf('') === 0);
check('named deeper after the fetch', fetchOutcome({ at: '1.3.6.1.4.1' }, { at: '1.3.6.1.4.1.9.9.109.1.1.1.1.8' }) === 'deeper');
check('named at the same place: no source defines it', fetchOutcome({ at: '1.3.6.1.4.1.9' }, { at: '1.3.6.1.4.1.9' }) === 'same');
check('no answer after the fetch is not progress', fetchOutcome({ at: '1.3.6.1.4.1' }, null) === 'same');

// The JSON Go sends is the JSON the component reads.
const workshop = read('internal/app/mibworkshop.go');
const tags = new Set([...workshop.matchAll(/json:"([A-Za-z]+)/g)].map((m) => m[1]));
const finder = read('frontend/src/mib/MibFinder.svelte');
for (const field of ['oid', 'named', 'at', 'indexBuilt', 'candidates', 'module', 'source', 'sourceName', 'subtree',
  'deepest', 'errors', 'also', 'inLibrary', 'fetched', 'missing', 'problem', 'imported', 'asked']) {
  check(`Go sends ${field}`, tags.has(field));
  check(`the finder reads ${field}`, new RegExp(`\\.${field}\\b`).test(finder));
}
const fetch = read('pkg/mibfetch/fetch.go');
for (const field of ['module', 'source', 'path', 'reason', 'detail']) {
  check(`a problem carries ${field}`, fetch.includes(`json:"${field}"`) && finder.includes(`problem.${field}`));
}

// Every reason Go gives a failed fetch is one the renderer knows and the locale names.
const goReasons = [...fetch.matchAll(/Reason[A-Z][a-z]+\s*=\s*"([a-z]+)"/g)].map((m) => m[1]);
const en = JSON.parse(read('frontend/src/i18n/en.json'));
check('Go declares the reasons', goReasons.length >= 5, goReasons.join(', '));
check('the renderer knows the same reasons', goReasons.length === PROBLEM_REASONS.length && goReasons.every((r) => PROBLEM_REASONS.includes(r)),
  `Go: ${goReasons.join(', ')}; renderer: ${PROBLEM_REASONS.join(', ')}`);
for (const r of PROBLEM_REASONS) {
  check(`en.json names the ${r} problem`, typeof en.mibFinder?.problem?.[r] === 'string');
}
check('an unknown reason falls back to one that is named', problemKey('surprise') === 'network');

// The demo has no network and no MIB folder: a fetch there is refused, never faked.
const dynamic = read('frontend/screenshots/bridge/dynamic.js');
check('the demo refuses a fetch', /^\s*MibIndexFetch:\s*'/m.test(dynamic));

process.exit(failures ? 1 : 0);
