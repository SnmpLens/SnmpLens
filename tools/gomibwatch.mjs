#!/usr/bin/env node
//
//   node tools/gomibwatch.mjs             report on the issue (the canary's scheduled run)
//   node tools/gomibwatch.mjs --dry-run   print what it would report and post nothing
//
// Says, in ONE issue, when gomib has moved past the version go.mod requires.
//
// Nothing else does. go.mod requires gomib by a pseudo-version — a commit —
// because gomib moved to github.com/gosnmp/gomib on 2026-11-18 and nothing is
// tagged at that path yet (v0.13.2 declares the old one). Dependabot follows
// tags, so it has nothing to propose for a commit; and the canary's run against
// gomib's latest commit fails on a regression only, so a gomib that moved and
// still loads netdisco-mibs said nothing at all.
//
// The issue is opened by the first run that finds gomib ahead, edited and
// commented on when what it reports changes — new commits, a release at the
// module's path, the canary's verdict on gomib's latest commit — and closed by
// the first run that finds go.mod requiring gomib's latest commit again. An
// opened issue and a comment are what GitHub notifies; a weekly run that finds
// nothing new says nothing, or the notifications would be read as noise.
//
// What it reported last is kept in the issue itself (a comment in its body),
// so a run needs no storage of its own and an issue closed by hand is simply
// opened again by the next run that finds gomib ahead.

import { execFileSync } from 'node:child_process';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');

export const UPSTREAM = 'gosnmp/gomib';
export const MODULE = 'github.com/gosnmp/gomib';
const MARKER = '<!-- gomib-watch ';
const SHOWN = 30;

// requiredGomib is the version go.mod requires, as `go list -m` reports it,
// with the commit when it is a pseudo-version (vX.Y.Z-0.yyyymmddhhmmss-abcdef
// abcdef, or the -pre.0. form). Anything but a version is refused: it goes into
// a request's path.
export function requiredGomib(version) {
  if (!/^v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(version)) throw new Error(`not a version of ${MODULE}: ${JSON.stringify(version)}`);
  const pseudo = version.match(/-(?:[0-9A-Za-z-]+\.)*\d{14}-([0-9a-f]{12})$/);
  return { version, commit: pseudo ? pseudo[1] : null };
}

// goListRequired asks Go which gomib go.mod requires, rather than reading the
// file a second way.
function goListRequired() {
  return execFileSync('go', ['list', '-m', '-f', '{{.Version}}', MODULE], { cwd: root, encoding: 'utf8' }).trim();
}

// compareSemver orders two versions as Go does: a pre-release sorts before its
// release, and a pseudo-version is a pre-release of the next patch.
export function compareSemver(a, b) {
  const parse = (v) => {
    const m = v.match(/^v(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+.*)?$/);
    return m && { core: [+m[1], +m[2], +m[3]], pre: m[4] ? m[4].split('.') : [] };
  };
  const x = parse(a);
  const y = parse(b);
  if (!x || !y) throw new Error(`not a semantic version: ${x ? b : a}`);
  for (let i = 0; i < 3; i++) if (x.core[i] !== y.core[i]) return x.core[i] < y.core[i] ? -1 : 1;
  if (!x.pre.length || !y.pre.length) return y.pre.length - x.pre.length;
  for (let i = 0; i < Math.min(x.pre.length, y.pre.length); i++) {
    const p = x.pre[i];
    const q = y.pre[i];
    if (p === q) continue;
    const pn = /^\d+$/.test(p);
    const qn = /^\d+$/.test(q);
    if (pn && qn) return +p < +q ? -1 : 1;
    if (pn !== qn) return pn ? -1 : 1;
    return p < q ? -1 : 1;
  }
  return x.pre.length - y.pre.length;
}

// newerReleases are the tags past the required version, newest first. A
// pre-release tag is left out: it is not what a pin should move to.
export function newerReleases(tags, required) {
  return tags
    .filter((t) => /^v\d+\.\d+\.\d+$/.test(t) && compareSemver(t, required) > 0)
    .sort((a, b) => compareSemver(b, a));
}

const short = (sha) => sha.slice(0, 7);
const firstLine = (message) => message.split('\n')[0];

// cell is a commit title as text in a table cell of OUR issue. Written as it
// is, gomib's "(#18)" would link SnmpLens's #18, and an @name in a title would
// notify somebody who never asked to hear from this repository. A zero-width
// space breaks both, and a link to the upstream pull request would put a
// mention in gomib's own timeline at every report: the commit links there.
export function cell(text) {
  return text
    .replace(/\\/g, '\\\\')
    .replace(/\|/g, '\\|')
    .replace(/#(?=\d)/g, '#\u200b')
    .replace(/@(?=[A-Za-z0-9])/g, '@\u200b');
}

function commitRows(commits) {
  const rows = commits.slice(-SHOWN).map((c) =>
    `| [\`${short(c.sha)}\`](https://github.com/${UPSTREAM}/commit/${c.sha}) | ${c.date.slice(0, 10)} | ${cell(firstLine(c.message))} |`);
  const hidden = commits.length - rows.length;
  return [
    '| Commit | Date | |',
    '|---|---|---|',
    ...(hidden > 0 ? [`| | | … and ${hidden} older |`] : []),
    ...rows,
  ].join('\n');
}

function canaryLine(canary) {
  if (!canary) return 'The canary did not load netdisco-mibs with gomib\'s latest commit in this run.';
  const verdict = canary.conclusion === 'success' ? 'loads netdisco-mibs as the pinned version does'
    : `**${canary.conclusion}** — read the run before moving the pin`;
  return `The canary with gomib's latest commit: ${verdict} ([the run](${canary.url})).`;
}

// stateOf is what a report is compared on from one run to the next.
export function stateOf(report) {
  return {
    head: report.head,
    release: report.release || '',
    canary: report.canary ? report.canary.conclusion : '',
  };
}

export function parseState(body) {
  const at = (body || '').indexOf(MARKER);
  if (at < 0) return null;
  const end = body.indexOf(' -->', at);
  try {
    return JSON.parse(body.slice(at + MARKER.length, end));
  } catch {
    return null;
  }
}

export function renderTitle(report) {
  if (report.release) return `gomib ${report.release} is released: go.mod requires ${report.required.version}`;
  return `gomib is ${report.commits.length} commit${report.commits.length === 1 ? '' : 's'} ahead of go.mod`;
}

export function renderBody(report) {
  const { required } = report;
  const pinned = required.commit
    ? `[\`${required.commit}\`](https://github.com/${UPSTREAM}/commit/${required.commit})`
    : `[${required.version}](https://github.com/${UPSTREAM}/releases/tag/${required.version})`;
  const target = report.release || report.head.slice(0, 12);
  const lines = [
    `${MARKER}${JSON.stringify(stateOf(report))} -->`,
    `\`go.mod\` requires gomib \`${required.version}\` (${pinned}).`,
    '',
  ];
  if (report.commits.length) {
    lines.push(
      `gomib's \`${report.branch}\` is **${report.commits.length} commit${report.commits.length === 1 ? '' : 's'}** ahead of it ([compare](${report.compareUrl})):`,
      '',
      commitRows(report.commits),
      '',
    );
  }
  if (report.status === 'diverged' || report.status === 'behind') {
    lines.push(`**The required commit is not on gomib's \`${report.branch}\`** (compare says \`${report.status}\`): it was rewritten or never merged there.`, '');
  }
  lines.push(report.release
    ? `**${report.release} is tagged at \`${MODULE}\`**: the pin can move from a commit to a release.`
    : `Nothing is tagged at \`${MODULE}\` after the required version.`);
  lines.push('', canaryLine(report.canary), '');
  lines.push(
    'To move the pin:',
    '',
    '```sh',
    `go get ${MODULE}@${target}`,
    'go mod tidy',
    '```',
    '',
    `then read [gomib's CHANGELOG](https://github.com/${UPSTREAM}/blob/${report.branch}/CHANGELOG.md) and run the tests: ` +
      '`TestTheMibEngineMatchesItsReference` and `gomibcontract_test.go` say what changed for SnmpLens. ' +
      'The pull request runs the canary with the new version.',
    '',
    `_Written by \`tools/gomibwatch.mjs\` (the gomib canary workflow). It closes this issue once \`go.mod\` requires gomib's latest commit._`,
  );
  return lines.join('\n');
}

// renderComment says what changed since the last report, which is what the
// notification is for: the body is the whole picture, the comment the news.
export function renderComment(prev, report) {
  const lines = [];
  if (prev.head !== report.head) {
    const seen = report.commits.findIndex((c) => c.sha === prev.head);
    const fresh = seen >= 0 ? report.commits.slice(seen + 1) : report.commits;
    if (fresh.length) {
      lines.push(`${fresh.length} new commit${fresh.length === 1 ? '' : 's'} on gomib's \`${report.branch}\` since the last report:`, '', commitRows(fresh), '');
    }
  }
  if ((prev.release || '') !== (report.release || '') && report.release) {
    lines.push(`**${report.release} is tagged at \`${MODULE}\`.**`, '');
  }
  if ((prev.canary || '') !== stateOf(report).canary && report.canary) {
    lines.push(canaryLine(report.canary), '');
  }
  return lines.join('\n').trim() || 'The report changed; the description above is up to date.';
}

// decide is what one run does with the issue it found, or did not.
export function decide(report, issue) {
  const moved = report.commits.length > 0 || Boolean(report.release) || report.status === 'diverged' || report.status === 'behind';
  if (!moved) {
    return issue
      ? { action: 'close', comment: `\`go.mod\` requires gomib's latest commit (\`${report.required.version}\`). Closing.` }
      : { action: 'none' };
  }
  const title = renderTitle(report);
  const body = renderBody(report);
  if (!issue) return { action: 'create', title, body };
  const prev = parseState(issue.body);
  if (prev && JSON.stringify(prev) === JSON.stringify(stateOf(report))) return { action: 'none' };
  return { action: 'update', title, body, comment: renderComment(prev || {}, report) };
}

// ---- GitHub -----------------------------------------------------------------

async function api(token, path, { method = 'GET', body } = {}) {
  const res = await fetch(`https://api.github.com${path}`, {
    method,
    headers: {
      Accept: 'application/vnd.github+json',
      'X-GitHub-Api-Version': '2022-11-28',
      'User-Agent': 'gomib-watch',
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(body ? { 'Content-Type': 'application/json' } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  return res.status === 204 ? null : res.json();
}

async function moduleOf(token, ref) {
  try {
    const file = await api(token, `/repos/${UPSTREAM}/contents/go.mod?ref=${encodeURIComponent(ref)}`);
    const text = Buffer.from(file.content, 'base64').toString('utf8');
    return (text.match(/^module\s+(\S+)/m) || [])[1] || '';
  } catch {
    return '';
  }
}

// latestCanary is the conclusion of this run's canary job against gomib's
// latest commit. The watch job runs after it, so it is final; a pull request
// runs no such job.
async function latestCanary(token, repo, runId) {
  if (!runId) return null;
  const { jobs } = await api(token, `/repos/${repo}/actions/runs/${runId}/jobs?per_page=100`);
  const job = jobs.find((j) => j.name === 'gomib latest');
  return job && job.conclusion ? { conclusion: job.conclusion, url: job.html_url } : null;
}

async function gather(token, repo, runId) {
  const required = requiredGomib(goListRequired());
  const { default_branch: branch } = await api(token, `/repos/${UPSTREAM}`);
  const base = required.commit || required.version;
  const cmp = await api(token, `/repos/${UPSTREAM}/compare/${base}...${branch}`);
  const commits = cmp.commits.map((c) => ({ sha: c.sha, date: c.commit.committer.date, message: c.commit.message }));
  const head = commits.length ? commits[commits.length - 1].sha : cmp.merge_base_commit.sha;
  const tags = (await api(token, `/repos/${UPSTREAM}/tags?per_page=100`)).map((t) => t.name);
  let release = '';
  for (const tag of newerReleases(tags, required.version)) {
    // A tag declaring the module's old path cannot be required at this one.
    if ((await moduleOf(token, tag)) === MODULE) {
      release = tag;
      break;
    }
  }
  return {
    required, branch, status: cmp.status, compareUrl: cmp.html_url, commits, head, release,
    canary: await latestCanary(token, repo, runId),
  };
}

async function findIssue(token, repo) {
  const issues = await api(token, `/repos/${repo}/issues?state=open&creator=${encodeURIComponent('github-actions[bot]')}&per_page=100`);
  return issues.find((i) => !i.pull_request && (i.body || '').includes(MARKER)) || null;
}

function repository() {
  if (process.env.GITHUB_REPOSITORY) return process.env.GITHUB_REPOSITORY;
  const url = execFileSync('git', ['remote', 'get-url', 'origin'], { cwd: root, encoding: 'utf8' }).trim();
  return url.replace(/^.*github\.com[:/]/, '').replace(/\.git$/, '');
}

async function main() {
  const dryRun = process.argv.includes('--dry-run');
  const token = process.env.GITHUB_TOKEN || '';
  const repo = repository();
  const report = await gather(token, repo, process.env.GITHUB_RUN_ID);
  const issue = await findIssue(token, repo);
  const step = decide(report, issue);

  const where = issue ? `#${issue.number}` : 'a new issue';
  const said = {
    none: issue ? `Nothing new for #${issue.number}.` : `go.mod requires gomib's latest commit (${report.required.version}); no issue open.`,
    create: `Would open ${where}: ${step.title}`,
    update: `Would update ${where} and comment.`,
    close: `Would close ${where}.`,
  }[step.action];
  const out = [dryRun ? said : said.replace(/^Would (\w+)/, (_, v) => v[0].toUpperCase() + v.slice(1)), ''];
  if (step.body) out.push(step.body, '');
  if (step.comment) out.push('Comment:', '', step.comment, '');
  // The workflow tees this into the job's summary.
  console.log(out.join('\n'));
  if (dryRun || step.action === 'none') return;

  if (!token) throw new Error('GITHUB_TOKEN is needed to post');
  if (step.action === 'create') {
    const created = await api(token, `/repos/${repo}/issues`, { method: 'POST', body: { title: step.title, body: step.body } });
    console.log(`Opened #${created.number}`);
    return;
  }
  if (step.action === 'update') {
    await api(token, `/repos/${repo}/issues/${issue.number}`, { method: 'PATCH', body: { title: step.title, body: step.body } });
  }
  await api(token, `/repos/${repo}/issues/${issue.number}/comments`, { method: 'POST', body: { body: step.comment } });
  if (step.action === 'close') {
    await api(token, `/repos/${repo}/issues/${issue.number}`, { method: 'PATCH', body: { state: 'closed', state_reason: 'completed' } });
  }
}

// Run as a command rather than imported by its test.
const invoked = process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (invoked) {
  main().catch((err) => {
    console.error(err.message);
    process.exit(1);
  });
}
