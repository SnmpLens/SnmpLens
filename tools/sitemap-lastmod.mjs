// Keep docs/sitemap.xml's <lastmod> dates true, and make a lie fail CI.
//
// The sitemap states the rule in its own comment — "bump lastmod in the same
// commit that edits a page; a date that never moves is worse than no date at
// all, because it is believed once and then discounted" — and nothing enforced
// it. changelog.html drifted a day behind within one release, and no tool
// referenced the file at all: `grep sitemap tools/*.mjs` returned nothing.
//
// The date is derived, never invented:
//
//   - a page with UNCOMMITTED changes is being edited now, so it gets today;
//   - otherwise it gets the author date of the last commit that touched it.
//
// Deliberately NOT `new Date()` for every entry on every run. Stamping today on
// a page nobody touched is the over-claiming direction, which is the one a
// crawler actually learns to distrust, and it is precisely the failure the
// file's own comment warns about.
//
//   node tools/sitemap-lastmod.mjs            rewrite the dates
//   node tools/sitemap-lastmod.mjs --check    fail if any is wrong (CI)
import { execFileSync } from 'node:child_process';
import { readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const sitemapPath = join(root, 'docs', 'sitemap.xml');
const check = process.argv.includes('--check');

const git = (...args) =>
  execFileSync('git', args, { cwd: root, encoding: 'utf8' }).trim();

// The URL in the sitemap maps to a file on disk. A URL ending in "/" is that
// directory's index.html — "/" itself, and the translated home pages, which are
// listed as https://snmplens.com/fr/ because that is the address GitHub Pages
// serves them at and the one their canonical names; everything else is the path
// as written. Derived from the sitemap rather than from a list here, so a page
// added to one and not the other is caught rather than skipped.
function fileFor(loc) {
  const path = loc.replace('https://snmplens.com/', '');
  return join('docs', path === '' || path.endsWith('/') ? path + 'index.html' : path);
}

// Every .html file under docs/, subdirectories included, as paths from the
// repository root. Reading docs/ alone let a page one directory down — fr/,
// de/, es/, zh/ — be indexable and unlisted without anything saying so.
function htmlUnder(dir) {
  const out = [];
  for (const e of readdirSync(join(root, dir), { withFileTypes: true })) {
    const rel = join(dir, e.name);
    if (e.isDirectory()) out.push(...htmlUnder(rel));
    else if (e.name.endsWith('.html')) out.push(rel);
  }
  return out;
}

// today, in the SAME timezone git uses.
//
// `%cs` is the committer date in LOCAL time; toISOString() is UTC. Between
// midnight and the offset they name different days — measured at 00:18 in
// +02:00, the tool wrote 2026-09-07 into the sitemap while the commit it
// belonged to was recorded as 2026-09-08. The next run then compares the two
// and fails, having been given both numbers by the same program. Two clocks
// for one date is the bug; this leaves one.
function today() {
  const d = new Date();
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

function lastmodFor(file) {
  // Staged or unstaged, either counts: the page is being changed in the commit
  // this run belongs to.
  const dirty = git('status', '--porcelain', '--', file) !== '';
  if (dirty) return today();
  const committed = git('log', '-1', '--format=%cs', '--', file);
  if (!committed) throw new Error(`${file} is not in git and has no changes; cannot date it`);
  return committed;
}

// A shallow clone cannot answer this question, and answers it WRONGLY rather
// than not at all — which is why this refuses instead of degrading.
//
// With `--depth 1` the single grafted commit appears to contain the whole tree,
// so `git log -1 --format=%cs -- <any file>` returns the date of the checkout.
// In --check mode that shows up as every date being wrong; in write mode it
// would have stamped today on all seven pages, which is the over-claiming
// direction this file exists to avoid. actions/checkout defaults to depth 1, so
// this is the normal state in CI unless fetch-depth: 0 is set.
if (git('rev-parse', '--is-shallow-repository') === 'true') {
  console.error('sitemap-lastmod: this is a SHALLOW clone, so every file looks as though it');
  console.error('changed in the one commit that was fetched. The dates cannot be derived.');
  console.error('');
  console.error('In CI, set `fetch-depth: 0` on the checkout step. Locally, run');
  console.error('`git fetch --unshallow`.');
  process.exit(1);
}

const xml = readFileSync(sitemapPath, 'utf8');
const entries = [...xml.matchAll(/<loc>([^<]+)<\/loc>\s*<lastmod>(\d{4}-\d{2}-\d{2})<\/lastmod>/g)];
if (entries.length === 0) {
  console.error('sitemap-lastmod: no <loc>/<lastmod> pairs found; the sitemap shape changed');
  process.exit(1);
}

// Every page a crawler may index is listed. A page added to docs/ and not here
// is found, if at all, by following links, and its date is never stated — which
// is how the documentation, split into fourteen pages, would have reached the
// index. A page asking not to be indexed (404.html) is the exception the
// comment at the top of the sitemap gives.
const listed = new Set(entries.map(([, loc]) => fileFor(loc)));
// docs/demo/index.html is found by this too, and passes because it says noindex.
const unlisted = htmlUnder('docs')
  .filter((f) => !/<meta name="robots" content="[^"]*noindex/.test(readFileSync(join(root, f), 'utf8')))
  .filter((f) => !listed.has(f));
if (unlisted.length) {
  console.error('sitemap-lastmod: these pages are indexable and not in the sitemap:\n  ' + unlisted.join('\n  '));
  console.error('\nAdd a <url> for each to docs/sitemap.xml, or mark the page noindex.');
  process.exit(1);
}

let out = xml;
const wrong = [];
for (const [block, loc, was] of entries) {
  const file = fileFor(loc);
  const now = lastmodFor(file);
  if (now === was) continue;
  wrong.push(`${loc}  ${was} -> ${now}`);
  out = out.replace(block, block.replace(`<lastmod>${was}</lastmod>`, `<lastmod>${now}</lastmod>`));
}

if (check) {
  if (wrong.length) {
    console.error('sitemap-lastmod: these dates do not match git:\n  ' + wrong.join('\n  '));
    console.error('\nRun: node tools/sitemap-lastmod.mjs');
    process.exit(1);
  }
  console.log(`sitemap-lastmod: ${entries.length} dates all match git.`);
  process.exit(0);
}

if (wrong.length === 0) {
  console.log(`sitemap-lastmod: ${entries.length} dates already correct; nothing written.`);
  process.exit(0);
}
writeFileSync(sitemapPath, out);
console.log(`sitemap-lastmod: updated ${wrong.length} of ${entries.length}:\n  ` + wrong.join('\n  '));
