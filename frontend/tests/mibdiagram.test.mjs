// The dependency diagram's layout (utils/mibDiagram.js).

import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { diagramOf, routePath, labelOf, boxWidth, neighbourhood, LAYOUT, MORE, INDEX } from '../src/utils/mibDiagram.js';

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

// A graph as MibDependencyGraph answers: a row per module, its imports and
// importers, present and loaded unless said otherwise.
function graphOf(edges, extra = {}) {
  const nodes = new Map();
  const get = (m) => {
    if (!nodes.has(m)) nodes.set(m, { module: m, present: true, loaded: true, imports: [], importedBy: [], ...(extra[m] || {}) });
    return nodes.get(m);
  };
  for (const [from, to] of edges) {
    get(from).imports.push(to);
    get(to).importedBy.push(from);
  }
  for (const m of Object.keys(extra)) get(m);
  return [...nodes.values()];
}
const byId = (d) => new Map(d.nodes.map((n) => [n.id, n]));
const edge = (d, from, to) => d.edges.find((e) => e.from === from && e.to === to);
// The first and the last point of a path.
const ends = (path) => {
  const nums = path.match(/-?\d+(\.\d+)?/g).map(Number);
  return { x1: nums[0], y1: nums[1], x2: nums[nums.length - 2], y2: nums[nums.length - 1] };
};

// A vendor MIB: it imports its SMI and the standard modules, its SMI imports
// SNMPv2-SMI too, and a report MIB imports it.
const vendor = graphOf([
  ['ACME-PROCESS-MIB', 'ACME-SMI'], ['ACME-PROCESS-MIB', 'SNMPv2-SMI'], ['ACME-PROCESS-MIB', 'SNMPv2-TC'],
  ['ACME-SMI', 'SNMPv2-SMI'], ['SNMPv2-TC', 'SNMPv2-SMI'], ['ACME-REPORT-MIB', 'ACME-PROCESS-MIB'],
]);
const d = diagramOf(vendor, 'ACME-PROCESS-MIB');
const n = byId(d);
check('the module is layer 0', n.get('ACME-PROCESS-MIB').layer === 0 && n.get('ACME-PROCESS-MIB').root);
check('what it imports directly is one layer down', n.get('ACME-SMI').layer === 1 && n.get('SNMPv2-TC').layer === 1);
check('a module imported directly and through another sits at the end of the longest chain', n.get('SNMPv2-SMI').layer === 2);
check('what imports it is one layer up', n.get('ACME-REPORT-MIB').layer === -1);
check('a layer is a row, and the rows go down', d.nodes.every((a) => d.nodes.every((b) =>
  (a.layer === b.layer) === (a.y === b.y) && (a.layer < b.layer) === (a.y < b.y))));
check('every arrow goes down', d.edges.every((e) => n.get(e.from).y < n.get(e.to).y));
check('an import another path reaches is implied', edge(d, 'ACME-PROCESS-MIB', 'SNMPv2-SMI')?.implied === true && d.implied === 1);
check('the others are not', d.edges.filter((e) => !e.implied).length === 5);
check('it needs three modules, one imports it', d.needs === 3 && d.importers === 1);
check('boxes are inside the drawing', d.nodes.every((b) => b.x >= 0 && b.y >= 0 && b.x + b.w <= d.width && b.y + b.h <= d.height));
check('boxes of one row keep their distance', d.nodes.every((a) => d.nodes.every((b) =>
  a === b || a.layer !== b.layer || a.x + a.w + LAYOUT.gap <= b.x + 0.01 || b.x + b.w + LAYOUT.gap <= a.x + 0.01)));
check('a box has a status', n.get('ACME-SMI').status === 'loaded');

// Every arrow, routed between the boxes of the layers it crosses.
const all = diagramOf(vendor, 'ACME-PROCESS-MIB', { every: true });
const long = edge(all, 'ACME-PROCESS-MIB', 'SNMPv2-SMI');
check('asked for every import, none is implied', all.implied === 0 && long && !long.implied);
check('an arrow crossing a layer goes straight through it', / L/.test(long.path));
const ln = byId(all);
const { x1, y1, x2, y2 } = ends(long.path);
check('an arrow leaves the bottom of its box and reaches the top of the other',
  y1 === ln.get('ACME-PROCESS-MIB').y + LAYOUT.height && y2 === ln.get('SNMPv2-SMI').y &&
  x1 > ln.get('ACME-PROCESS-MIB').x && x1 < ln.get('ACME-PROCESS-MIB').x + ln.get('ACME-PROCESS-MIB').w &&
  x2 > ln.get('SNMPv2-SMI').x && x2 < ln.get('SNMPv2-SMI').x + ln.get('SNMPv2-SMI').w);
const leaving = all.edges.filter((e) => e.from === 'ACME-PROCESS-MIB').map((e) => ends(e.path).x1);
check('arrows leaving one box leave it apart', new Set(leaving).size === leaving.length);
const reaching = all.edges.filter((e) => e.to === 'SNMPv2-SMI').map((e) => ends(e.path).x2);
check('arrows reaching one box reach it apart', new Set(reaching).size === reaching.length);
const xs = (path) => path.match(/-?\d+(\.\d+)?/g).map(Number).filter((_, i) => i % 2 === 0);
const fan = diagramOf(graphOf([
  ['R', 'A'], ['A', 'Z'], ['R', 'B'], ['B', 'Z'], ['R', 'C'], ['C', 'Z'], ['R', 'Z'], ['R', 'Y'], ['Y', 'Z'],
  ['R', 'W'], ['W', 'Z'], ['R', 'Q'], ['Q', 'P'], ['P', 'Z'],
]), 'R', { every: true });
check('every arrow is inside the drawing', fan.edges.every((e) => xs(e.path).every((x) => x >= 0 && x <= fan.width)),
  `${Math.max(...fan.edges.flatMap((e) => xs(e.path)))} > ${fan.width}`);
check('the points an arrow crosses through are not boxes', all.nodes.every((b) => !b.id.startsWith('~')));

// A module the graph does not know: missing, or the index's, drawn with the
// imports it would bring.
const absent = graphOf([['ACME-USER-MIB', 'ACME-GONE-MIB']], { 'ACME-GONE-MIB': { present: false } });
check('an import nobody declares is missing', byId(diagramOf(absent, 'ACME-USER-MIB')).get('ACME-GONE-MIB').status === 'missing');
check('so is one the graph does not name', byId(diagramOf([], 'X', { rootImports: ['NOWHERE-MIB'] })).get('NOWHERE-MIB').status === 'missing');
const fromIndex = byId(diagramOf(vendor, 'CISCO-NEW-MIB', { rootImports: ['SNMPv2-SMI', 'ACME-SMI'] }));
check('a module the graph lacks is drawn with the imports it is given',
  fromIndex.get('SNMPv2-SMI')?.layer === 2 && fromIndex.get('ACME-SMI')?.layer === 1);
check('a module of the index is said so, the graph having no word for it',
  byId(diagramOf(vendor, 'CISCO-NEW-MIB', { rootImports: ['SNMPv2-SMI'], rootStatus: INDEX })).get('CISCO-NEW-MIB').status === INDEX);
check('built in is said', byId(diagramOf(graphOf([['A', 'RFC1155-SMI']],
  { 'RFC1155-SMI': { present: false, builtIn: true } }), 'A')).get('RFC1155-SMI').status === 'builtin');
check('not loaded is said', byId(diagramOf(graphOf([['A', 'B']], { B: { loaded: false } }), 'A')).get('B').status === 'notloaded');

// A cycle ends, and its closing arrow goes back up, beside the boxes.
const cycle = diagramOf(graphOf([['A', 'B'], ['B', 'C'], ['C', 'A']]), 'A');
const closing = cycle.edges.filter((e) => e.back);
check('a cycle is drawn once', cycle.nodes.length === 3);
check('the arrow closing it is the one going back', closing.length === 1 && closing[0].from === 'C' && closing[0].to === 'A');
check('it goes up on the right', ends(closing[0].path).y1 > ends(closing[0].path).y2 && cycle.width >= Math.max(...cycle.nodes.map((b) => b.x + b.w)) + LAYOUT.loop);
check('a module importing itself draws nothing more', diagramOf(graphOf([['A', 'A']]), 'A').edges.length === 0);

// SNMPv2-SMI is imported by everything: the importers stop, and say so.
const many = graphOf(Array.from({ length: 20 }, (_, i) => [`M${String(i).padStart(2, '0')}`, 'SNMPv2-SMI']));
const m = diagramOf(many, 'SNMPv2-SMI', { maxImporters: 8 });
check('eight importers are drawn', m.nodes.filter((b) => b.layer === -1 && b.id !== MORE).length === 8);
check('and a box for the rest', byId(m).get(MORE)?.more === 12 && m.more === 12 && m.importers === 20);
check('the importers drawn are the first by name', byId(m).has('M00') && !byId(m).has('M19'));

// Bounds: a deep chain stops, and counts what it left out.
const chain = graphOf(Array.from({ length: 12 }, (_, i) => [`C${i}`, `C${i + 1}`]));
const deep = diagramOf(chain, 'C0', { maxDepth: 4 });
check('the chain stops at the depth asked', Math.max(...deep.nodes.map((b) => b.layer)) === 4 && deep.hidden === 1);
const wide = diagramOf(graphOf(Array.from({ length: 30 }, (_, i) => ['W', `D${i}`])), 'W', { maxNodes: 10 });
check('and at the number of boxes asked', wide.nodes.length === 10 && wide.hidden === 21);
const shallow = diagramOf(graphOf([['R', 'A'], ['A', 'B'], ['B', 'X'], ['R', 'X']]), 'R', { maxDepth: 1 });
check('a module cut on one path is drawn when a shorter one reaches it', byId(shallow).has('X') && !byId(shallow).has('B'));

// The order in a row follows the arrows: a tree is drawn with no crossing.
function crossings(diagram) {
  const at = byId(diagram);
  const segs = diagram.edges.filter((e) => !e.back && !e.implied).map((e) => [at.get(e.from), at.get(e.to)])
    .filter(([a, b]) => b.layer === a.layer + 1);
  let c = 0;
  for (let i = 0; i < segs.length; i++) {
    for (let j = i + 1; j < segs.length; j++) {
      const [a1, b1] = segs[i];
      const [a2, b2] = segs[j];
      if (a1.layer === a2.layer && (a1.x - a2.x) * (b1.x - b2.x) < 0) c++;
    }
  }
  return c;
}
const tree = graphOf([['R', 'Z'], ['R', 'A'], ['Z', 'Z1'], ['Z', 'Z2'], ['A', 'A1'], ['A', 'A2'], ['A2', 'A21']]);
check('a tree has no crossing', crossings(diagramOf(tree, 'R')) === 0, `${crossings(diagramOf(tree, 'R'))}`);
const t = byId(diagramOf(tree, 'R'));
check('a parent sits over its only child', Math.abs(t.get('A2').x + t.get('A2').w / 2 - (t.get('A21').x + t.get('A21').w / 2)) < 1);

// Curves and labels.
check('a curve comes down from a box and goes into the next from above',
  routePath([{ x: 10, y: 30 }, { x: 50, y: 100 }]) === 'M10,30 C10,65 50,65 50,100');
check('it goes straight through a layer it crosses',
  routePath([{ x: 10, y: 30 }, { x: 20, y: 76 }, { x: 20, y: 104 }, { x: 40, y: 150 }]).includes(' L20,104 '));
check('no points, no curve', routePath([]) === '' && routePath(null) === '');
check('a long name is cut', labelOf('X'.repeat(40)) === 'X'.repeat(31) + '…' && labelOf('IF-MIB') === 'IF-MIB');
check('the longest names of a Cisco library are not', labelOf('CISCO-ENTITY-VENDORTYPE-OID-MIB') === 'CISCO-ENTITY-VENDORTYPE-OID-MIB');
check('a box grows with its name, within bounds', boxWidth('IF-MIB') === LAYOUT.minWidth &&
  boxWidth('SNMP-FRAMEWORK-MIB') > boxWidth('SNMPv2-SMI') && boxWidth('X'.repeat(80)) === LAYOUT.maxWidth);

// A hover lights a box's arrows — the implied ones too — and the boxes at their other ends.
const lit = neighbourhood(d, 'SNMPv2-SMI');
check('a hover lights the arrows in and out', lit.edges.size === 3 && lit.nodes.has('ACME-SMI') && lit.nodes.has('ACME-PROCESS-MIB'));
check('nothing hovered, nothing lit', neighbourhood(d, '').edges.size === 0);

check('no module, no diagram', diagramOf(vendor, '').nodes.length === 0 && diagramOf(null, 'X').nodes.length === 1);

// internal/native/testdata/mibdiagram.json is what this layout draws for
// fifteen graphs; mibdiagram_test.go holds the native window's to it. Changed
// here, the file is written again and the Go follows.
const shared = JSON.parse(readFileSync(join(process.cwd(), '..', 'internal', 'native', 'testdata', 'mibdiagram.json'), 'utf8'));
for (const [i, c] of shared.cases.entries()) {
  const got = diagramOf(c.graph, c.root, c.options);
  const drawn = { ...got, edges: got.edges.map(({ from, to, back, implied, path }) => ({ from, to, back, implied, path })) };
  check(`graph ${i} is drawn as the native window's table says`, JSON.stringify(drawn) === JSON.stringify(c.diagram));
}

if (failures) {
  console.error(`\n${failures} failure(s)`);
  process.exit(1);
}
console.log('\nmibdiagram: all passed');
