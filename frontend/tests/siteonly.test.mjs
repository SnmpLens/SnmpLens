/**
 * tools/siteonly.mjs decides that Windows and macOS have nothing to say of a change,
 * and one let through by mistake would show nowhere.
 *
 *   node tests/siteonly.test.mjs
 */
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { siteOnly, changed } from '../../tools/siteonly.mjs';

const root = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
let failed = 0;
const is = (got, want, what) => {
  if (got === want) return;
  failed++;
  console.error(`siteonly: ${what}: ${got}, not ${want}`);
};

const page = 'docs/changelog.html';
for (const f of [page, 'docs/fr/index.html', 'docs/sitemap.xml', 'docs/assets/img/og-card.png', 'README.md', 'CLAUDE.md',
  'tools/comparison.json', 'design/mcp.md', '.claude/rules/updates.md']) {
  is(siteOnly([page, f]), true, f);
}
for (const f of ['embeds.go', 'pkg/guide/words.tsv', 'pkg/guide/README.md', 'frontend/src/i18n/fr.json', 'tools/comparison.mjs',
  'tools/siteonly.mjs', '.github/workflows/ci.yml', 'build/linux/snmplens.spec', 'go.mod', 'LICENSE', 'notdocs/a.html',
  'internal/docs/a.html', '.claude/settings.json', 'design/probe/main.go', 'docs/a:b.html', '"docs/\\303\\251.html"', 'docs/a b.html']) {
  is(siteOnly([page, f]), false, f);
}
is(siteOnly([]), false, 'nothing known to have changed');

// Of what the list lets through, the application takes the pages and nothing else.
const embeds = execFileSync('git', ['grep', '-hE', '^//go:embed ', '--', '*.go', ':!third_party'], { cwd: root, encoding: 'utf8' })
  .split('\n').filter(Boolean).flatMap((l) => l.split(' ').slice(1));
is(embeds.length > 5, true, 'the embedded files found');
for (const e of embeds.filter((e) => /^(docs|design|\.claude|README|tools)/.test(e))) {
  is(/^docs\/([a-z]{2}\/)?\*\.html$/.test(e), true, `embedded: ${e}`);
}

// A source file moved into the site is not a page.
const dir = mkdtempSync(join(tmpdir(), 'siteonly-'));
const here = process.cwd();
try {
  const git = (...a) => execFileSync('git', ['-c', 'user.name=t', '-c', 'user.email=t@example.com', '-c', 'commit.gpgsign=false', ...a], { cwd: dir, encoding: 'utf8' });
  git('init', '-q');
  mkdirSync(join(dir, 'pkg')); mkdirSync(join(dir, 'docs'));
  writeFileSync(join(dir, 'pkg', 'a.go'), 'package a\n\n// The same text, long enough to be known again.\n');
  git('add', '-A'); git('commit', '-qm', 'one');
  renameSync(join(dir, 'pkg', 'a.go'), join(dir, 'docs', 'a.go'));
  git('add', '-A'); git('commit', '-qm', 'two');
  process.chdir(dir);
  is(changed('HEAD^1', 'HEAD').join(' '), 'docs/a.go pkg/a.go', 'a file that moved');
} finally {
  process.chdir(here);
  rmSync(dir, { recursive: true, force: true });
}

// The names a merge waits for are written in the repository's rules: the job that answers
// for Windows and macOS bears the ones of the job that builds there.
const ci = readFileSync(join(root, '.github/workflows/ci.yml'), 'utf8');
const names = [...ci.matchAll(/^    name: (Build & test .*)$/gm)].map((m) => m[1]);
is(names.length, 2, 'the jobs that build, or answer for it');
is(new Set(names).size, 1, 'their name');

if (failed) process.exit(1);
console.log('siteonly: the site is told from the rest.');
