#!/usr/bin/env node
//
//   node tools/docsnext.mjs            check the marks (CI)
//   node tools/docsnext.mjs --release  settle them, before the tag
//
// The pages of docs/ are live as soon as they are on main, and SnmpLens carries them as
// its own documentation (pkg/guide). So what a version brings is written with it and
// marked until that version is out:
//
//   data-next hidden   the site hides it, SnmpLens shows it
//   data-old           the site shows it, SnmpLens leaves it out: what the first replaces
//
// --release takes the first two attributes off and the second's elements out, then writes
// the menus again, since a section that was hidden is in none.
import { execFileSync } from 'node:child_process';
import { readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const docs = join(root, 'docs');
const release = process.argv.includes('--release');
const problems = [];

// Tags as they are written, comments and scripts apart.
const TAG = /<!--[\s\S]*?-->|<script\b[\s\S]*?<\/script\b[^>]*>|<(\/?)([a-z][a-z0-9]*)\b((?:"[^"]*"|'[^']*'|[^>"'])*)>/gi;
const VOID = new Set(['br', 'hr', 'img', 'input', 'link', 'meta', 'source', 'wbr', 'col']);
const has = (attrs, name) => new RegExp(`(?:^|\\s)${name}(?=[\\s=]|$)`).test(attrs.replace(/"[^"]*"|'[^']*'/g, '""'));
const line = (html, at) => html.slice(0, at).split('\n').length;

// Where the element whose tag begins at `from` ends.
function endOf(html, from, name) {
  TAG.lastIndex = from;
  let depth = 0;
  for (let m; (m = TAG.exec(html)); ) {
    if (m[2]?.toLowerCase() !== name) continue;
    depth += m[1] ? -1 : 1;
    if (depth === 0) return TAG.lastIndex;
  }
  return -1;
}

// The pages, and what is translated of them in the folder of each language.
const files = ['', 'de/', 'es/', 'fr/', 'zh/'].flatMap((dir) => readdirSync(join(docs, dir)).filter((f) => f.endsWith('.html')).map((f) => dir + f));

let left = 0;
for (const file of files) {
  const html = readFileSync(join(docs, file), 'utf8');
  const cuts = []; // [from, to, what takes its place]
  TAG.lastIndex = 0;
  for (let m; (m = TAG.exec(html)); ) {
    const [tag, close, name, attrs] = m;
    if (close || !name) continue;
    const next = has(attrs, 'data-next');
    const old = has(attrs, 'data-old');
    if (!next && !old) continue;
    left++;
    const where = `docs/${file}:${line(html, m.index)}`;
    const after = TAG.lastIndex;
    if (next && old) problems.push(`${where}: both data-next and data-old`);
    else if (next && !has(attrs, 'hidden')) problems.push(`${where}: data-next without hidden: the site would show what no released version has`);
    else if (next) cuts.push([m.index, after, tag.replace(/\s+data-next(?:="[^"]*")?(?=[\s>])/, '').replace(/\s+hidden(?=[\s>])/, '')]);
    else if (VOID.has(name.toLowerCase())) cuts.push([m.index, after, '']);
    else {
      const end = endOf(html, m.index, name.toLowerCase());
      if (end < 0) problems.push(`${where}: <${name} data-old> is never closed`);
      else {
        cuts.push([m.index, end, '']);
        TAG.lastIndex = end;
        continue;
      }
    }
    TAG.lastIndex = after;
  }
  if (!release || problems.length || !cuts.length) continue;
  let out = '';
  let at = 0;
  for (const [from, to, put] of cuts) {
    out += html.slice(at, from) + put;
    at = to;
    if (put) continue;
    // A line it was alone on goes with it.
    const before = out.slice(out.lastIndexOf('\n') + 1);
    const rest = html.slice(at).match(/^[ \t]*\n/);
    if (/^[ \t]*$/.test(before) && rest) {
      out = out.slice(0, out.length - before.length);
      at += rest[0].length;
    }
  }
  writeFileSync(join(docs, file), out + html.slice(at));
  console.log(`docsnext: settled docs/${file}`);
}

if (problems.length) {
  console.error('docsnext: ' + problems.join('\ndocsnext: '));
  process.exit(1);
}
if (release) {
  for (const tool of ['doctoc.mjs', 'sitemap-lastmod.mjs']) {
    execFileSync(process.execPath, [join(root, 'tools', tool)], { stdio: 'inherit' });
  }
} else {
  console.log(`docsnext: ${left} marks wait for the next release.`);
}
