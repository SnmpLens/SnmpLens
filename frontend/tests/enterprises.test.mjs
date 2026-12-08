// tools/enterprises.mjs makes the table pkg/enterprise embeds from IANA's
// registry, and watches the registry monthly. These hold its reading of the
// registry — what is kept, and what never is — and what it reports, without a
// network.
import { readFileSync } from 'node:fs';

import {
  parseRegistry, renderTable, parseTable, diff, issueReport, clean, MIN_ENTRIES,
} from '../../tools/enterprises.mjs';

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

// The registry's own shape, CRLF included, with what it holds besides names.
const registryText = [
  'PRIVATE ENTERPRISE NUMBERS',
  '',
  '(last updated 2026-12-07)',
  '',
  'Decimal',
  '| Organization',
  '| | Contact',
  '| | | Email',
  '| | | |',
  '0',
  '  Reserved',
  '    Internet Assigned Numbers Authority',
  '      iana&iana.org',
  '9',
  '  ciscoSystems',
  '    Dave Jones',
  '      davej&cisco.com',
  '74',
  '  AT&T',
  '    Somebody',
  '      someone&att.com',
  '1106',
  '  Uni-QLennart Norlanderlennart.norlander&uniq.se',
  '    or',
  '      mib&uniq.se',
  '2636',
  '  Juniper   Networks,\tInc.',
  '    Somebody Else',
  '      else&juniper.net',
  '4000',
  '  Unassigned',
  '5000',
  '  ---none---',
  '',
  'End of Document',
].join('\r\n');

const reg = parseRegistry(registryText);
check('the date is read', reg.updated === '2026-12-07', reg.updated);
check('organisations are kept', reg.entries.get(9) === 'ciscoSystems' && reg.entries.get(74) === 'AT&T');
check('a name is one clean line', reg.entries.get(2636) === 'Juniper Networks, Inc.', reg.entries.get(2636));
check('reserved, unassigned and none are nobody', !reg.entries.has(0) && !reg.entries.has(4000) && !reg.entries.has(5000));
check('an entry with an address run into it is left out whole', !reg.entries.has(1106));
const kept = [...reg.entries.values()].join('\n');
check('no contact and no address is kept', !/Dave Jones|davej|cisco\.com|Somebody/.test(kept), kept);
check('clean turns control characters into spaces', clean(' a\u0007b\t c ') === 'a b c');

// The table round-trips, in number order, with its date.
const text = renderTable(reg);
const back = parseTable(text);
check('the table reads back as written', back.updated === reg.updated
  && JSON.stringify([...back.entries]) === JSON.stringify([...reg.entries].sort((a, b) => a[0] - b[0])));
check('in number order', /\n9\tciscoSystems\n74\tAT&T\n2636\t/.test(text), text);

// The committed table is exactly what the script writes: nobody edited it by
// hand, and pkg/enterprise reads what was meant.
const committed = readFileSync(new URL('../../pkg/enterprise/enterprises.tsv', import.meta.url), 'utf8');
const table = parseTable(committed);
check('the committed table is the registry', table.entries.size >= MIN_ENTRIES, `${table.entries.size} numbers`);
check('as the script writes it', renderTable(table) === committed.replace(/\r\n/g, '\n'));

// What the watch reports.
const newer = parseRegistry(registryText.replace('ciscoSystems', 'Cisco Systems').replace('(last updated 2026-12-07)', '(last updated 2027-01-04)')
  + '\r\n67990\r\n  New Org\r\n    A Person\r\n      a&new.example\r\n');
const d = diff(reg, newer);
check('added, renamed, removed', d.added.length === 1 && d.renamed.length === 1 && d.removed.length === 0, JSON.stringify(d));
const report = issueReport(reg, newer);
check('a change is reported', report.moved && report.title === "IANA's enterprise numbers changed: 1 added, 1 renamed", report.title);
check('with what changed', report.body.includes('| 9 | ciscoSystems | Cisco Systems |') && report.body.includes('| 67990 | New Org |'));
check('and how to take it', report.body.includes('node tools/enterprises.mjs'));
check('the state is the registry\'s date and content', report.state.updated === '2027-01-04' && /^[0-9a-f]{16}$/.test(report.state.digest));
check('the same registry is the same state', JSON.stringify(issueReport(reg, newer).state) === JSON.stringify(report.state));
check('nothing moved, nothing reported', !issueReport(reg, parseRegistry(registryText)).moved);

const hostile = parseRegistry(registryText.replace('ciscoSystems', 'Evil | thanks @someone'));
const body = issueReport(reg, hostile).body;
check('a name cannot end a cell or notify anybody', body.includes('Evil \\| thanks @​someone'), body);

if (failures) {
  console.error(`\n${failures} failing`);
  process.exit(1);
}
console.log('\nenterprises: all passed');
