#!/usr/bin/env node
//
//   node tools/enterprises.mjs                    rewrite pkg/enterprise/enterprises.tsv from IANA's registry
//   node tools/enterprises.mjs --watch            say on the issue how the registry differs from it (CI, monthly)
//   node tools/enterprises.mjs --watch --dry-run  print what it would say, post nothing
//
// pkg/enterprise names the organisation an OID under enterprises (1.3.6.1.4.1)
// belongs to, from IANA's registry of Private Enterprise Numbers. The table it
// embeds is made here, and only here: the number and the organisation, never
// the contact or the e-mail address the registry lists beside them, which name
// people and are of no use to anyone reading a walk.
//
// The registry is dedicated to the public domain (CC0 1.0) by the Joint
// Statement of IANA and IETF Concerning Copyright Rights in the Protocol
// Registries, 10 November 2021 (https://www.iana.org/help/licensing-terms).
//
// IANA assigns numbers every week, so the table is always a little behind; what
// matters is that it is never silently years behind. The watch runs monthly and
// keeps one issue (tools/watchissue.mjs) saying what the registry has that the
// table does not. Taking it is running this script and committing the file.

import { readFileSync, writeFileSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import * as watch from './watchissue.mjs';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const tablePath = join(root, 'pkg', 'enterprise', 'enterprises.tsv');

export const REGISTRY = 'https://www.iana.org/assignments/enterprise-numbers.txt';
const KEY = 'enterprises-watch';
const SHOWN = 40;

// A download that is not the registry — an error page, a truncated transfer —
// must not become a table that names nothing. The registry had 67 987 numbers
// on 2026-12-07 and only grows.
export const MIN_ENTRIES = 60000;

// What the registry writes where no organisation holds the number.
const PLACEHOLDER = /^(?:reserved|unassigned|-*none-*)$/i;

// An e-mail address, as the registry writes one (`&` for `@`). A handful of
// entries have the organisation, the contact and the address run together on
// one line — "NabiscoKen ChristChristK&nabisco.com" — and the person cannot be
// told apart from the organisation, so the entry is left out whole: the table
// names organisations and nobody else.
const ADDRESS = /[^\s&]+&[^\s&]+\.[A-Za-z]{2,}/;

// clean is an organisation's name on one line: the registry is UTF-8 text
// somebody typed, with runs of spaces, and a tab would split the table's line.
export function clean(name) {
  return name.replace(/[\u0000-\u001f\u007f]/g, ' ').replace(/\s+/g, ' ').trim();
}

// parseRegistry reads IANA's text: a number alone on its line, the
// organisation on the next indented by two spaces, then the contact (four) and
// the e-mail address (six), which are skipped.
export function parseRegistry(text) {
  const lines = text.split(/\r?\n/);
  const updated = (text.match(/\(last updated (\d{4}-\d{2}-\d{2})\)/) || [])[1] || '';
  const entries = new Map();
  for (let i = 0; i < lines.length - 1; i++) {
    if (!/^\d+$/.test(lines[i])) continue;
    const n = Number(lines[i]);
    const org = lines[i + 1];
    if (n > 0xffffffff || !/^ {2}\S/.test(org)) continue;
    const name = clean(org);
    if (name && !PLACEHOLDER.test(name) && !ADDRESS.test(name)) entries.set(n, name);
  }
  return { updated, entries };
}

export function renderTable({ updated, entries }) {
  const lines = [
    `# IANA Private Enterprise Numbers: ${REGISTRY}`,
    `# last updated ${updated}`,
    '# CC0 1.0: Joint Statement of IANA and IETF Concerning Copyright Rights in the Protocol Registries (2021).',
    '# The number and the organisation, nothing else. Written by tools/enterprises.mjs: do not edit.',
  ];
  for (const n of [...entries.keys()].sort((a, b) => a - b)) lines.push(`${n}\t${entries.get(n)}`);
  return lines.join('\n') + '\n';
}

export function parseTable(text) {
  let updated = '';
  const entries = new Map();
  for (const line of text.split(/\r?\n/)) {
    const date = line.match(/^# last updated (\S+)/);
    if (date) updated = date[1];
    if (!line || line.startsWith('#')) continue;
    const tab = line.indexOf('\t');
    if (tab > 0) entries.set(Number(line.slice(0, tab)), line.slice(tab + 1));
  }
  return { updated, entries };
}

// diff is what the registry has that the table does not, number by number.
export function diff(table, registry) {
  const added = [];
  const removed = [];
  const renamed = [];
  for (const [n, name] of registry.entries) {
    if (!table.entries.has(n)) added.push([n, name]);
    else if (table.entries.get(n) !== name) renamed.push([n, table.entries.get(n), name]);
  }
  for (const [n, name] of table.entries) if (!registry.entries.has(n)) removed.push([n, name]);
  const order = (a, b) => a[0] - b[0];
  return { added: added.sort(order), removed: removed.sort(order), renamed: renamed.sort(order) };
}

// cell is an organisation's name in a table cell of our issue: a pipe would end
// the cell, and an @name would notify somebody.
const cell = (text) => text.replace(/\\/g, '\\\\').replace(/\|/g, '\\|').replace(/@(?=[A-Za-z0-9])/g, '@\u200b');

function counts(d) {
  return [
    d.added.length && `${d.added.length} added`,
    d.renamed.length && `${d.renamed.length} renamed`,
    d.removed.length && `${d.removed.length} removed`,
  ].filter(Boolean).join(', ');
}

function rows(header, list, render) {
  if (!list.length) return [];
  const shown = list.slice(0, SHOWN).map(render);
  return [header, '', ...shown, ...(list.length > SHOWN ? [`| … | and ${list.length - SHOWN} more | |`.replace(/ \| \|$/, ' |')] : []), ''];
}

// issueReport is the report in the terms tools/watchissue.mjs keeps an issue in.
export function issueReport(table, registry) {
  const d = diff(table, registry);
  const moved = d.added.length + d.removed.length + d.renamed.length > 0;
  const digest = createHash('sha256').update(renderTable(registry)).digest('hex').slice(0, 16);
  const body = [
    `\`pkg/enterprise/enterprises.tsv\` is IANA's registry of ${table.updated || 'an unknown date'}; [the registry](${REGISTRY}) of ${registry.updated} differs: ${counts(d)}.`,
    '',
    ...rows('| Number | Was | Is |\n|---|---|---|', d.renamed, ([n, was, is]) => `| ${n} | ${cell(was)} | ${cell(is)} |`),
    ...rows('| Number | Removed |\n|---|---|', d.removed, ([n, name]) => `| ${n} | ${cell(name)} |`),
    ...rows('| Number | Added |\n|---|---|', d.added, ([n, name]) => `| ${n} | ${cell(name)} |`),
    'To take it:',
    '',
    '```sh',
    'node tools/enterprises.mjs',
    'go test ./pkg/enterprise/',
    '```',
    '',
    'and commit `pkg/enterprise/enterprises.tsv`.',
    '',
    '_Written by `tools/enterprises.mjs` (the IANA enterprise numbers workflow). It closes this issue once the table matches the registry._',
  ].join('\n');
  return {
    moved,
    state: { updated: registry.updated, digest },
    title: `IANA's enterprise numbers changed: ${counts(d)}`,
    body,
    comment: (prev) => `The registry moved again${prev.updated ? ` since ${prev.updated}` : ''} (last updated ${registry.updated}): ${counts(d)} against the table. The description above is up to date.`,
    closing: `\`pkg/enterprise/enterprises.tsv\` matches IANA's registry of ${registry.updated}. Closing.`,
  };
}

async function fetchRegistry() {
  const res = await fetch(REGISTRY, { headers: { 'User-Agent': 'enterprise-numbers' } });
  if (!res.ok) throw new Error(`${REGISTRY}: ${res.status}`);
  const registry = parseRegistry(await res.text());
  if (registry.entries.size < MIN_ENTRIES || !registry.updated) {
    throw new Error(`${REGISTRY} reads as ${registry.entries.size} numbers, last updated "${registry.updated}": not the registry`);
  }
  return registry;
}

async function main() {
  const registry = await fetchRegistry();
  if (!process.argv.includes('--watch')) {
    writeFileSync(tablePath, renderTable(registry));
    console.log(`${tablePath}: ${registry.entries.size} numbers, last updated ${registry.updated}`);
    return;
  }
  const table = parseTable(readFileSync(tablePath, 'utf8'));
  await watch.keepIssue({
    key: KEY, report: issueReport(table, registry), dryRun: process.argv.includes('--dry-run'),
    token: process.env.GITHUB_TOKEN || '', repo: watch.repository(root),
    quiet: `The table matches IANA's registry of ${registry.updated}; no issue open.`,
  });
}

// Run as a command rather than imported by its test.
const invoked = process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (invoked) {
  main().catch((err) => {
    console.error(err.message);
    process.exit(1);
  });
}
