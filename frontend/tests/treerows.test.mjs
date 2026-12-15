// The compact MIB tree: one row per chain of single children, naming the last
// node of the chain, and the keyboard walking rows rather than nodes.
import { chainOf, visibleRows, rowOf, unfold } from '../src/utils/treeRows.js';

let failed = 0;
function expect(what, got, want) {
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    console.error(`FAIL  ${what}: ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    failed++;
  }
}

function node(oid, name, children = []) {
  const n = { oid, name, children, expanded: false };
  for (const c of children) c.parent = n;
  return n;
}

// iso › org › dod › internet, then mgmt and private under internet.
const mgmt = node('1.3.6.1.2', 'mgmt', [node('1.3.6.1.2.1', 'mib-2')]);
const priv = node('1.3.6.1.4', 'private', [node('1.3.6.1.4.1', 'enterprises')]);
const internet = node('1.3.6.1', 'internet', [mgmt, priv]);
const iso = node('1', 'iso', [node('1.3', 'org', [node('1.3.6', 'dod', [internet])])]);
const names = (rows) => rows.map((r) => r.end.name);

expect('the chain', chainOf(iso, true).map((n) => n.name), ['iso', 'org', 'dod', 'internet']);
expect('not compact', chainOf(iso, false).map((n) => n.name), ['iso']);

let rows = visibleRows([iso], true);
expect('folded, one row naming its last node', names(rows), ['internet']);
unfold(rows[0]);
rows = visibleRows([iso], true);
expect('unfolded, the last node\'s children', names(rows), ['internet', 'mib-2', 'enterprises']);
expect('a node of the chain is that row', rowOf(rows, { oid: '1.3.6' }), 0);
expect('the row of a folded chain under it', rowOf(rows, { oid: '1.3.6.1.2' }), 1);
expect('no row', rowOf(rows, { oid: '2' }), -1);

iso.expanded = true;
rows = visibleRows([iso], false);
// Unfolding the compact row unfolded every node of its chain, so the full
// view shows them one under the other.
expect('not compact, node by node', names(rows), ['iso', 'org', 'dod', 'internet', 'mgmt', 'private']);

if (failed) process.exit(1);
console.log('PASS  a compact row names the last node of its chain');
