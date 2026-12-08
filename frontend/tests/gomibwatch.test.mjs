// tools/gomibwatch.mjs tells us when gomib has moved past the version go.mod
// requires. It runs once a week on main and nowhere else posts anything, so a
// mistake in it is a notification that never comes — or one every week that
// teaches everybody to ignore it. These hold its decisions, without a network.
import { readFileSync } from 'node:fs';

import {
  requiredGomib, compareSemver, newerReleases, decide, parseState, stateOf, cell,
} from '../../tools/gomibwatch.mjs';

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

// The watcher asks `go list -m` for the module at this path: go.mod must
// require it there, or the watch fails instead of watching the old one.
const goMod = readFileSync(new URL('../../go.mod', import.meta.url), 'utf8');
const listed = (goMod.match(/^\s*(?:require\s+)?github\.com\/gosnmp\/gomib\s+(\S+)/m) || [])[1] || '';
check('go.mod requires gomib at its module path', Boolean(listed), listed);
check('and the watcher reads that version', requiredGomib(listed).version === listed);

const pseudo = requiredGomib('v0.13.3-0.20261119144159-7184e8af4c20');
check('a pseudo-version is read as its commit', pseudo.commit === '7184e8af4c20', pseudo.commit);
const preRelease = requiredGomib('v1.0.0-rc.1.0.20261201000000-abcdefabcdef');
check('a pseudo-version after a pre-release too', preRelease.commit === 'abcdefabcdef', preRelease.commit);
check('a release is not a commit', requiredGomib('v0.14.0').commit === null);
for (const bad of ['', '../../user', 'v0.13.2/../../x', 'main']) {
  let threw = false;
  try { requiredGomib(bad); } catch { threw = true; }
  check(`${JSON.stringify(bad)} is not taken for a version`, threw);
}

// A commit title from gomib, in a table cell of our issue.
const title = cell('Preserve module header OIDs (#18) | thanks @someone \\o/');
check('a pipe does not end the cell', !/[^\\]\|/.test(title), title);
check('a backslash is escaped before the pipe is', title.includes('\\\\o/'), title);
check('"#18" does not link one of OUR issues', !/#\d/.test(title), title);
check('"@someone" notifies nobody', !/@[A-Za-z0-9]/.test(title), title);

// Ordered as Go orders them: a pseudo-version is a pre-release of the next patch.
const p = 'v0.13.3-0.20261119144159-7184e8af4c20';
check('v0.13.2 < the pseudo-version', compareSemver('v0.13.2', p) < 0);
check('the pseudo-version < v0.13.3', compareSemver(p, 'v0.13.3') < 0);
check('v0.13.3 < v0.14.0', compareSemver('v0.13.3', 'v0.14.0') < 0);
check('v0.9.0 < v0.10.0, by number', compareSemver('v0.9.0', 'v0.10.0') < 0);
check('rc.2 < rc.10', compareSemver('v1.0.0-rc.2', 'v1.0.0-rc.10') < 0);
check('newer releases, newest first, pre-releases left out',
  JSON.stringify(newerReleases(['v0.13.2', 'v0.13.3', 'v0.14.0-rc.1', 'v0.14.0', 'v0.9.0', 'latest'], p)) === '["v0.14.0","v0.13.3"]');

// What one run does.
const commit = (n) => ({ sha: `${n}`.repeat(40).slice(0, 40), date: '2026-12-01T00:00:00Z', message: `Change ${n}\n\nbody` });
const report = (over) => ({
  required: { version: p, commit: '7184e8af4c20' }, branch: 'main', status: 'ahead',
  compareUrl: 'https://github.com/gosnmp/gomib/compare/x...main', commits: [], head: '7184e8af4c20', release: '',
  canary: null, ...over,
});
const two = report({ commits: [commit(1), commit(2)], head: commit(2).sha });

check('nothing moved, nothing open: silence', decide(report({ status: 'identical' }), null).action === 'none');
const opened = decide(two, null);
check('gomib ahead, nothing open: an issue', opened.action === 'create' && /2 commits ahead/.test(opened.title));
check('the issue lists the commits', opened.body.includes('Change 1') && opened.body.includes('Change 2'));
check('the issue carries what it reported', JSON.stringify(parseState(opened.body)) === JSON.stringify(stateOf(two)));
check('the issue says how to move the pin', opened.body.includes(`go get github.com/gosnmp/gomib@${commit(2).sha.slice(0, 12)}`));

const issue = { number: 7, body: opened.body };
check('the same report a week later: silence', decide(two, issue).action === 'none');

const three = report({ commits: [commit(1), commit(2), commit(3)], head: commit(3).sha });
const moved = decide(three, issue);
check('a new commit: the issue is updated and commented on', moved.action === 'update' && Boolean(moved.comment));
check('the comment names only the new commit', moved.comment.includes('Change 3') && !moved.comment.includes('Change 1'), moved.comment);

const failing = decide(report({ ...two, canary: { conclusion: 'failure', url: 'https://example.invalid/run' } }), issue);
check('the canary failing on gomib\'s latest: commented on', failing.action === 'update' && /failure/.test(failing.comment));

const released = decide(report({ ...two, release: 'v0.14.0' }), issue);
check('a release at the module path: commented on, and the pin moves to it',
  released.action === 'update' && released.comment.includes('v0.14.0') && released.body.includes('@v0.14.0') && /released/.test(released.title));

const caughtUp = decide(report({ status: 'identical' }), issue);
check('go.mod caught up: the issue closes', caughtUp.action === 'close');

const rewritten = decide(report({ status: 'diverged' }), null);
check('a required commit no longer on main is reported', rewritten.action === 'create' && rewritten.body.includes('not on gomib'));

if (failures) {
  console.error(`\n${failures} failing`);
  process.exit(1);
}
console.log('\ngomibwatch: all passed');
