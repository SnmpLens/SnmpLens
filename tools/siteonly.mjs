/**
 * Whether what changed is the site alone, which ci.yml asks before it starts.
 *
 *   node tools/siteonly.mjs            in a workflow: writes site=true or site=false
 *   node tools/siteonly.mjs FROM TO    says it of two commits
 *
 * The pages are in the application, for the documentation it shows, so a change to
 * them builds and tests it. But they are the same bytes on every platform: one is
 * enough, and a Mac was waited for twenty-six minutes to say again what Linux had said.
 *
 * What is wrong here is silent: a file let through by mistake is one Windows and macOS
 * never see. So it is a list of what is known to be the same everywhere, anything else
 * runs everything, and so does a question that has no answer.
 */
import { execFileSync } from 'node:child_process';
import { appendFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

// Of letters every file system takes: a name Windows refuses is a checkout that fails there.
const known = [
  /^docs\/[A-Za-z0-9._/-]+$/, // the site
  /^(README|SECURITY|CLAUDE)\.md$/,
  /^tools\/comparison\.json$/, // what README.md and docs/comparison.html are written from
  /^(design|\.claude)\/[A-Za-z0-9._/-]+\.md$/, // for whoever works on it
];

export const siteOnly = (files) => files.length > 0 && files.every((f) => known.some((k) => k.test(f)));

const git = (...args) => execFileSync('git', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] });

// A file that moved is one that went and one that came: named by where it is now alone, a
// source file moved into docs/ would be a page.
export const changed = (from, to) => git('diff', '--name-only', '--no-renames', from, to).split('\n').filter(Boolean);

// What a run is about: a pull request is what merging it does to main, and a push all
// that it pushed. A run started by hand or by the clock is about everything.
function range({ EVENT, BEFORE }) {
  if (EVENT === 'pull_request') return ['HEAD^1', 'HEAD'];
  if (EVENT !== 'push' || !/^[0-9a-f]{40}$/.test(BEFORE) || /^0+$/.test(BEFORE)) return null;
  git('fetch', '--quiet', '--depth=1', 'origin', BEFORE);
  return [BEFORE, 'HEAD'];
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  let files = [];
  try {
    const of = process.argv.length > 3 ? process.argv.slice(2, 4) : range(process.env);
    if (of) files = changed(...of);
  } catch (e) {
    console.log(`What changed could not be read: ${e.message}`);
  }
  const site = siteOnly(files);
  const others = files.filter((f) => !siteOnly([f]));
  console.log(site ? `The site alone, ${files.length} files: Linux says it for the others.`
    : `Everything runs: ${others.length ? `${others.slice(0, 5).join(', ')}${others.length > 5 ? `, and ${others.length - 5} more` : ''}` : 'no list of files'}.`);
  if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, `site=${site}\n`);
}
