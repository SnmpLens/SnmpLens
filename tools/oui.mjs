#!/usr/bin/env node
//
//   node tools/oui.mjs    rewrite pkg/oui/oui.tsv from the IEEE's registries
//
// pkg/oui says who made a network card, from the first digits of its hardware
// address. The table it embeds is made here, and only here, from the three
// registries of address blocks the IEEE publishes: the prefix and the
// organisation, never the postal address listed beside them. They change every
// week and a table a year old is wrong for new makers alone, so it is made again
// when a release is prepared.

import { writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const tablePath = join(root, 'pkg', 'oui', 'oui.tsv');

// How many hexadecimal digits each registry assigns, and the fewest entries it
// may have: a download that is not the registry must not become a table that
// names nothing. They had 40 000, 6 700 and 7 300 on 2026-12-25 and only grow.
export const REGISTRIES = [
  { url: 'https://standards-oui.ieee.org/oui/oui.csv', digits: 6, least: 35000 },
  { url: 'https://standards-oui.ieee.org/oui28/mam.csv', digits: 7, least: 5000 },
  { url: 'https://standards-oui.ieee.org/oui36/oui36.csv', digits: 9, least: 6000 },
];

// Who holds a block that says nothing of the card: the IEEE for one it divided,
// which the longer prefixes name, and one kept private.
const NOBODY = /^(?:ieee registration authority|private)$/i;

// parseCSV reads quoted fields, which hold commas, quotes and line breaks.
export function parseCSV(text) {
  const rows = [];
  let row = [], field = '', quoted = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quoted) {
      if (c !== '"') field += c;
      else if (text[i + 1] === '"') { field += '"'; i++; } else quoted = false;
    } else if (c === '"') quoted = true;
    else if (c === ',') { row.push(field); field = ''; } else if (c === '\n') {
      row.push(field.replace(/\r$/, ''));
      rows.push(row);
      row = []; field = '';
    } else field += c;
  }
  if (field || row.length) rows.push([...row, field]);
  return rows;
}

// clean is an organisation's name on one line.
export function clean(name) {
  return name.replace(/[\u0000-\u001f\u007f]/g, ' ').replace(/\s+/g, ' ').trim();
}

export function entriesOf(text, digits) {
  const out = new Map();
  for (const [, prefix = '', name = ''] of parseCSV(text)) {
    if (prefix.length !== digits || !/^[0-9A-F]+$/.test(prefix)) continue;
    const org = clean(name);
    if (org && !NOBODY.test(org)) out.set(prefix, org);
  }
  return out;
}

export function renderTable(updated, registries) {
  const lines = [
    '# The makers of network cards, by the first digits of their addresses:',
    ...REGISTRIES.map((r) => `# ${r.url}`),
    `# last updated ${updated}`,
    '# The prefix and the organisation, nothing else. Written by tools/oui.mjs: do not edit.',
  ];
  for (const entries of registries) for (const p of [...entries.keys()].sort()) lines.push(`${p}\t${entries.get(p)}`);
  return lines.join('\n') + '\n';
}

async function main() {
  const got = await Promise.all(REGISTRIES.map(async ({ url, digits, least }) => {
    const res = await fetch(url, { headers: { 'User-Agent': 'oui-table' } });
    if (!res.ok) throw new Error(`${url}: ${res.status}`);
    const entries = entriesOf(await res.text(), digits);
    if (entries.size < least) throw new Error(`${url} reads as ${entries.size} entries: not the registry`);
    return entries;
  }));
  writeFileSync(tablePath, renderTable(new Date().toISOString().slice(0, 10), got));
  console.log(`${tablePath}: ${got.reduce((n, e) => n + e.size, 0)} prefixes`);
}

const invoked = process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (invoked) {
  main().catch((err) => {
    console.error(err.message);
    process.exit(1);
  });
}
