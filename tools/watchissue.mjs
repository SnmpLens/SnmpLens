// One issue per watcher, kept by a scheduled job: what tools/gomibwatch.mjs
// and tools/enterprises.mjs share.
//
// A watcher reports something that moved outside this repository — gomib past
// the pinned commit, IANA's registry past the table SnmpLens embeds — and the
// issue is how that reaches somebody: GitHub notifies an opened issue and a
// comment. So the rules are about notifying once:
//
//   - the issue is opened by the first run that finds something moved;
//   - it is edited, and commented on, only when what it reports changed;
//   - a run that finds nothing new posts nothing, or the notification would be
//     read as noise and then not read;
//   - it is closed by the first run that finds nothing moved any more.
//
// What a run reported is kept in the issue's body, as a comment
// (`<!-- key {state} -->`), so a watcher needs no storage of its own, and an
// issue closed by hand is simply opened again by the next run that finds
// something.

import { execFileSync } from 'node:child_process';

export function stamp(key, state) {
  return `<!-- ${key} ${JSON.stringify(state)} -->`;
}

export function parseState(body, key) {
  const marker = `<!-- ${key} `;
  const at = (body || '').indexOf(marker);
  if (at < 0) return null;
  const end = body.indexOf(' -->', at);
  try {
    return JSON.parse(body.slice(at + marker.length, end));
  } catch {
    return null;
  }
}

// decideIssue is what one run does with the issue it found, or did not.
//
// report: { moved, state, title, body, comment(prevState), closing }
export function decideIssue(key, report, issue) {
  if (!report.moved) {
    return issue ? { action: 'close', comment: report.closing } : { action: 'none' };
  }
  const body = `${stamp(key, report.state)}\n${report.body}`;
  if (!issue) return { action: 'create', title: report.title, body };
  const prev = parseState(issue.body, key);
  if (prev && JSON.stringify(prev) === JSON.stringify(report.state)) return { action: 'none' };
  return { action: 'update', title: report.title, body, comment: report.comment(prev || {}) };
}

// ---- GitHub -----------------------------------------------------------------

export async function api(token, path, { method = 'GET', body } = {}) {
  const res = await fetch(`https://api.github.com${path}`, {
    method,
    headers: {
      Accept: 'application/vnd.github+json',
      'X-GitHub-Api-Version': '2022-11-28',
      'User-Agent': 'watch-issue',
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(body ? { 'Content-Type': 'application/json' } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  return res.status === 204 ? null : res.json();
}

export async function findIssue(token, repo, key) {
  const issues = await api(token, `/repos/${repo}/issues?state=open&creator=${encodeURIComponent('github-actions[bot]')}&per_page=100`);
  return issues.find((i) => !i.pull_request && (i.body || '').includes(`<!-- ${key} `)) || null;
}

export function repository(root) {
  if (process.env.GITHUB_REPOSITORY) return process.env.GITHUB_REPOSITORY;
  const url = execFileSync('git', ['remote', 'get-url', 'origin'], { cwd: root, encoding: 'utf8' }).trim();
  return url.replace(/^.*github\.com[:/]/, '').replace(/\.git$/, '');
}

// keepIssue finds the watcher's issue, decides, says what it does on stdout
// (the workflow tees it into the job's summary) and, unless dryRun, does it.
// `quiet` is what to say when there is nothing to report and no issue open.
export async function keepIssue({ key, report, dryRun, token, repo, quiet }) {
  const issue = await findIssue(token, repo, key);
  const step = decideIssue(key, report, issue);

  const where = issue ? `#${issue.number}` : 'a new issue';
  const said = {
    none: issue ? `Nothing new for #${issue.number}.` : quiet,
    create: `Would open ${where}: ${step.title}`,
    update: `Would update ${where} and comment.`,
    close: `Would close ${where}.`,
  }[step.action];
  const out = [dryRun ? said : said.replace(/^Would (\w+)/, (_, v) => v[0].toUpperCase() + v.slice(1)), ''];
  if (step.body) out.push(step.body, '');
  if (step.comment) out.push('Comment:', '', step.comment, '');
  console.log(out.join('\n'));
  if (dryRun || step.action === 'none') return step;

  if (!token) throw new Error('GITHUB_TOKEN is needed to post');
  if (step.action === 'create') {
    const created = await api(token, `/repos/${repo}/issues`, { method: 'POST', body: { title: step.title, body: step.body } });
    console.log(`Opened #${created.number}`);
    return step;
  }
  if (step.action === 'update') {
    await api(token, `/repos/${repo}/issues/${issue.number}`, { method: 'PATCH', body: { title: step.title, body: step.body } });
  }
  await api(token, `/repos/${repo}/issues/${issue.number}/comments`, { method: 'POST', body: { body: step.comment } });
  if (step.action === 'close') {
    await api(token, `/repos/${repo}/issues/${issue.number}`, { method: 'PATCH', body: { state: 'closed', state_reason: 'completed' } });
  }
  return step;
}
