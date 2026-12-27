// Write the documentation's menu from one list, and make a page that differs fail CI.
//
// Every documentation page carries the same left column, <nav class="toc">: the
// groups, the pages in each, and under the page being read its own sections. It
// was copied by hand into each of the fourteen pages that had it, which is how
// a page added to one copy and not the others would go unnoticed: each copy
// looks right on its own. The list of pages lives HERE, once; the sections
// come from the page itself, so they cannot name a heading that is not there.
//
// A page's sections are read from its <div class="doc-body">, in order:
//
//   - a <section id="…">, labelled with the text of its own <h2>;
//   - an <h2 id="…"> that is not the heading of such a section (the guides are
//     written as headings, not sections).
//
// Either may carry data-toc="…" when the menu should say something shorter or
// different from the heading — "Monitoring" under a page called Monitoring says
// nothing, and a guide's "unsupportedSecLevels — "Unsupported security level""
// takes three lines of a 232-pixel column. h3 and deeper are not listed.
//
// The hub's index (documentation.html) is written by hand, because each entry
// carries a description, but it lists the same pages under the same groups. That
// is checked here too: a page added to the menu and not the hub, or the other way
// round, fails.
//
//   node tools/doctoc.mjs            rewrite every page's menu
//   node tools/doctoc.mjs --check    fail if any page's menu is not what this writes (CI)
import { readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const docs = join(root, 'docs');
const check = process.argv.includes('--check');

// The menu. A group with no name is the hub's own link, above the first group.
const GROUPS = [
  { name: null, pages: [['documentation.html', 'Overview']] },
  {
    name: 'Start',
    pages: [
      ['getting-started.html', 'Getting started'],
      ['update.html', 'Updating'],
    ],
  },
  {
    name: 'Reading devices',
    pages: [
      ['snmp-operations.html', 'Operations and versions'],
      ['targets-and-credentials.html', 'Targets and credentials'],
      ['snmp-tables.html', 'SNMP tables'],
    ],
  },
  {
    name: 'MIBs',
    pages: [
      ['mib-library.html', 'Managing MIBs'],
      ['mib-editor.html', 'Diagnostics and editor'],
    ],
  },
  {
    name: 'Watching',
    pages: [
      ['snmp-trap-receiver.html', 'Traps and informs'],
      ['snmp-monitoring.html', 'Monitoring'],
      ['snmp-dashboards.html', 'Dashboards and presets'],
    ],
  },
  { name: 'Alerting', pages: [['snmp-alerting.html', 'Events and alerts']] },
  { name: 'Simulator', pages: [['snmp-simulator.html', 'Simulated devices']] },
  { name: 'AI agents', pages: [['ai-agent.html', 'Agents and the Assistant']] },
  {
    name: "A team's server",
    pages: [
      ['team-server.html', 'How it works'],
      ['server-install.html', 'Install a server'],
      ['server-sign-in.html', 'Accounts and sign-in'],
      ['server-security.html', 'Security'],
      ['server-log.html', 'Log and record'],
    ],
  },
  {
    name: 'Network and reference',
    pages: [
      ['network-discovery.html', 'Discovery and maps'],
      ['network-tools.html', 'Network tools'],
      ['settings-and-files.html', 'Settings, files and privacy'],
      ['troubleshooting.html', 'Troubleshooting'],
    ],
  },
  {
    name: 'Guides',
    pages: [
      ['snmpv3-errors.html', 'SNMPv3 errors'],
      ['snmp-traps-not-received.html', 'Traps not received'],
      ['mib-not-loading.html', 'Why a MIB will not load'],
      ['cisco-mac-table-snmp.html', 'A Cisco MAC table over SNMP'],
      ['snmp-counter-wrap.html', 'Counter wraps'],
    ],
  },
];

const HUB = 'documentation.html';
const pages = GROUPS.flatMap((g) => g.pages.map(([file]) => file));

// The block this writes, found by its opening tag and its own closing tag. It
// holds no other <nav>, so the first </nav> after the opening one is its end.
const NAV = /^[ \t]*<nav class="toc"[^>]*>[\s\S]*?<\/nav>\n/m;

const problems = [];
const fail = (file, message) => problems.push(`${file}: ${message}`);

const attr = (tag, name) => {
  const m = tag.match(new RegExp(`\\s${name}="([^"]*)"`));
  return m ? m[1] : null;
};

// The text of a heading as the menu shows it: tags dropped, white space folded.
// Entities are left as written, since the result goes back into HTML. Read a
// character at a time rather than by a pattern removing <...>, which leaves a
// tag behind when a dropped one splits it (<scr<b>ipt>): nothing between a <
// and its > is kept, nested or not, so no < ever reaches the menu.
const text = (html) => {
  let out = '';
  let depth = 0;
  for (const c of html) {
    if (c === '<') depth++;
    else if (c === '>') {
      if (depth > 0) depth--;
      else out += '&gt;';
    } else if (depth === 0) out += c;
  }
  return out.replace(/\s+/g, ' ').trim();
};

function sectionsOf(file, html) {
  const open = html.indexOf('<div class="doc-body">');
  const close = html.indexOf('</main>');
  if (open < 0 || close < open) {
    fail(file, 'no <div class="doc-body"> inside <main>; the menu reads the sections from it');
    return [];
  }
  const body = html.slice(open, close);
  const out = [];
  // The heading a <section id> was labelled with, so that an id on it too does
  // not list the same place twice.
  const taken = new Set();
  for (const m of body.matchAll(/<(section|h2)\b[^>]*>/g)) {
    const [tag, kind] = m;
    const id = attr(tag, 'id');
    if (!id || taken.has(m.index)) continue;
    // What the next release brings is hidden until then (tools/docsnext.mjs).
    if (/\shidden\b/.test(tag)) continue;
    let label = attr(tag, 'data-toc');
    if (kind === 'section') {
      // Its own heading, never the next section's: looked for before its end.
      const h2 = /<h2\b[^>]*>([\s\S]*?)<\/h2>/g;
      h2.lastIndex = m.index + tag.length;
      const head = h2.exec(body);
      const end = body.indexOf('</section>', m.index);
      if (!head || (end >= 0 && head.index > end)) {
        fail(file, `<section id="${id}"> has no <h2> to name it`);
        continue;
      }
      taken.add(head.index);
      label ??= text(head[1]);
    } else {
      const end = body.indexOf('</h2>', m.index);
      label ??= text(body.slice(m.index + tag.length, end));
    }
    if (!label) {
      fail(file, `the section "#${id}" has no text to show in the menu`);
      continue;
    }
    out.push([id, label]);
  }
  return out;
}

function menuFor(file, sections) {
  const lines = ['  <nav class="toc" aria-label="Documentation">'];
  lines.push('    <details>');
  lines.push('      <summary>Documentation</summary>');
  lines.push('      <div class="toc-list">');
  GROUPS.forEach((group, i) => {
    if (i > 0) lines.push('');
    if (group.name) lines.push(`        <strong>${group.name}</strong>`);
    for (const [href, label] of group.pages) {
      if (href !== file) {
        lines.push(`        <a href="${href}">${label}</a>`);
        continue;
      }
      lines.push(`        <a href="${href}" aria-current="page">${label}</a>`);
      for (const [id, sub] of sections) lines.push(`        <a class="sub" href="#${id}">${sub}</a>`);
    }
  });
  lines.push('      </div>');
  lines.push('    </details>');
  lines.push('  </nav>');
  return lines.join('\n') + '\n';
}

// The hub lists every page of the menu, under the same groups and in the same
// order, each with what it covers.
function checkHub(html) {
  const groups = [...html.matchAll(/<section class="doc-group">([\s\S]*?)<\/section>/g)].map(([, block]) => ({
    name: text((block.match(/<h2\b[^>]*>([\s\S]*?)<\/h2>/) || [, ''])[1]),
    pages: [...block.matchAll(/<li><a href="([^"]+)"/g)].map(([, href]) => href),
  }));
  const want = GROUPS.filter((g) => g.name).map((g) => ({ name: g.name, pages: g.pages.map(([href]) => href) }));
  const show = (list) => list.map((g) => `${g.name}: ${g.pages.join(', ')}`).join('\n    ');
  if (JSON.stringify(groups) !== JSON.stringify(want)) {
    fail(HUB, `its index does not list the menu's pages under the menu's groups.\n  The menu:\n    ${show(want)}\n  The index:\n    ${show(groups)}`);
  }
}

// A page with a menu that the list does not know would keep a copy nothing
// rewrites, which is the drift this exists to end.
for (const name of readdirSync(docs)) {
  if (!name.endsWith('.html') || pages.includes(name)) continue;
  if (/<nav class="toc"/.test(readFileSync(join(docs, name), 'utf8'))) {
    fail(name, 'carries the documentation menu but is not in the list in tools/doctoc.mjs');
  }
}

const changed = [];
for (const file of pages) {
  const path = join(docs, file);
  let html;
  try {
    html = readFileSync(path, 'utf8');
  } catch {
    fail(file, 'is in the menu and does not exist');
    continue;
  }
  if (file === HUB) checkHub(html);
  const found = html.match(new RegExp(NAV.source, 'gm')) || [];
  if (found.length !== 1) {
    fail(file, `has ${found.length} <nav class="toc"> blocks; it needs exactly one`);
    continue;
  }
  const next = html.replace(NAV, menuFor(file, sectionsOf(file, html)));
  if (next === html) continue;
  changed.push(file);
  if (!check) writeFileSync(path, next);
}

if (problems.length) {
  console.error('doctoc: ' + problems.join('\ndoctoc: '));
  process.exit(1);
}
if (check) {
  if (changed.length) {
    console.error('doctoc: these pages do not carry the menu tools/doctoc.mjs writes:\n  ' + changed.join('\n  '));
    console.error('\nRun: node tools/doctoc.mjs');
    process.exit(1);
  }
  console.log(`doctoc: the menu on all ${pages.length} documentation pages is current.`);
} else if (changed.length) {
  console.log(`doctoc: rewrote the menu on ${changed.length} of ${pages.length} pages:\n  ` + changed.join('\n  '));
} else {
  console.log(`doctoc: the menu on all ${pages.length} documentation pages is already current; nothing written.`);
}
