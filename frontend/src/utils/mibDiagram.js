// The dependency diagram of the MIB Library (miblibrary/DependencyDiagram.svelte):
// one module, the modules importing it above, and what it imports — and what
// that imports in turn — in layers below, an arrow for each IMPORTS.
//
// A layered drawing in the manner of Sugiyama's: every module in the layer of
// the longest chain of imports leading to it, an arrow spanning several layers
// routed through a point in each, the layers ordered so that arrows cross as
// little as they can, then placed so that they run straight.
//
// Pure: Go's graph in (MibDependencyGraph, one row per module with its
// imports and importers), boxes and curves out. Nothing here calls the bridge
// or reads the DOM, so the layout is tested under node.

import { statusOf, MISSING } from './mibGraph.js';

/** The geometry, in pixels. A box's width follows its label. */
export const LAYOUT = {
  height: 28,
  rowGap: 46,
  gap: 14,
  pad: 16,
  char: 6.7,
  inset: 34,
  minWidth: 84,
  maxWidth: 250,
  moreWidth: 110,
  dummyWidth: 6,
  loop: 56,
};

/** How many characters of a module's name a box shows. */
export const LABEL_CHARS = 32;

/** A module no file of the library declares and a source holds: what the graph cannot say. */
export const INDEX = 'index';

/** The id of the box standing for the importers not drawn. */
export const MORE = '+more';

/** A module's name as its box shows it, cut with an ellipsis when too long. */
export function labelOf(module, chars = LABEL_CHARS) {
  const s = String(module || '');
  return s.length > chars ? s.slice(0, chars - 1) + '…' : s;
}

/** The width of a box showing this label: a dot, the text, a margin. */
export function boxWidth(label) {
  const w = Math.round(LAYOUT.inset + String(label || '').length * LAYOUT.char);
  return Math.min(LAYOUT.maxWidth, Math.max(LAYOUT.minWidth, w));
}

const unique = (list) => [...new Set((Array.isArray(list) ? list : []).filter(Boolean))];
const mean = (xs) => xs.reduce((s, x) => s + x, 0) / xs.length;

/**
 * The diagram of a module.
 *
 * What it imports is followed breadth first, bounded by maxNodes and maxDepth;
 * what is left out is counted in `hidden`. What imports it is one layer, the
 * first maxImporters by name and a box for the rest — SNMPv2-SMI is imported
 * by every module of a library.
 *
 * An import that another path already reaches (a module importing SNMPv2-SMI
 * and CISCO-SMI, which imports SNMPv2-SMI) is `implied`: drawn only when one
 * of its ends is pointed at, unless `every` asks for every arrow. Without
 * that, every module of a vendor draws an arrow to SNMPv2-SMI, SNMPv2-TC and
 * SNMPv2-CONF across the whole drawing. An import closing a cycle is `back`,
 * the one arrow going up.
 *
 * rootImports stands for the module's imports when the graph does not know
 * it: a module the index offers and no file of the library declares; and
 * rootStatus for its state, INDEX, which the graph has no word for.
 */
export function diagramOf(graph, root, options = {}) {
  const { rootImports = null, rootStatus = '', maxImporters = 8, maxNodes = 60, maxDepth = 8, every = false } = options;
  const byModule = new Map((Array.isArray(graph) ? graph : []).filter((n) => n && n.module).map((n) => [n.module, n]));
  if (!root) return empty();

  const importsOf = (m) => {
    const n = byModule.get(m);
    if (n) return unique(n.imports).filter((d) => d !== m);
    return m === root && Array.isArray(rootImports) ? unique(rootImports).filter((d) => d !== m) : [];
  };

  // What it needs, breadth first: the bounds cut at the shallowest place.
  const discovered = [root];
  const depth = new Map([[root, 0]]);
  for (let i = 0; i < discovered.length; i++) {
    const m = discovered[i];
    if (depth.get(m) >= maxDepth) continue;
    for (const dep of importsOf(m)) {
      if (depth.has(dep) || discovered.length >= maxNodes) continue;
      depth.set(dep, depth.get(m) + 1);
      discovered.push(dep);
    }
  }
  const drawn = new Set(discovered);
  const hidden = new Set();
  for (const m of discovered) for (const dep of importsOf(m)) if (!drawn.has(dep)) hidden.add(dep);

  // Depth first over what is drawn: an arrow to a module still on the path
  // closes a cycle; the finish order is a topological order of the rest.
  const kids = new Map();
  const back = [];
  const finished = [];
  const state = new Map();
  const visit = (m) => {
    state.set(m, 'open');
    const list = [];
    for (const dep of importsOf(m)) {
      if (!drawn.has(dep)) continue;
      if (state.get(dep) === 'open') {
        back.push({ from: m, to: dep });
        continue;
      }
      list.push(dep);
      if (!state.has(dep)) visit(dep);
    }
    kids.set(m, list);
    state.set(m, 'done');
    finished.push(m);
  };
  visit(root);

  // The layer of the longest chain from the module: every arrow goes down.
  const layer = new Map([[root, 0]]);
  for (const m of [...finished].reverse()) {
    for (const c of kids.get(m) || []) layer.set(c, Math.max(layer.get(c) ?? 0, layer.get(m) + 1));
  }

  // Which imports another path already reaches.
  const reach = new Map();
  for (const m of finished) {
    const r = new Set();
    for (const c of kids.get(m) || []) {
      r.add(c);
      for (const x of reach.get(c) || []) r.add(x);
    }
    reach.set(m, r);
  }
  const forward = [];
  for (const m of discovered) {
    const list = kids.get(m) || [];
    for (const dep of list) {
      const implied = list.some((c) => c !== dep && reach.get(c)?.has(dep));
      forward.push({ from: m, to: dep, implied: implied && !every });
    }
  }

  // The importers, one layer above; those already below (a cycle through the
  // module) are drawn there.
  const allImporters = unique(byModule.get(root)?.importedBy).filter((m) => !drawn.has(m)).sort();
  const importers = allImporters.slice(0, maxImporters);
  const more = allImporters.length - importers.length;
  for (const m of importers) layer.set(m, -1);

  // The boxes, and a point in each layer an arrow crosses.
  const layers = new Map();
  const width = new Map();
  const place = (id, l, w) => {
    if (!layers.has(l)) layers.set(l, []);
    layers.get(l).push(id);
    layer.set(id, l);
    width.set(id, w);
  };
  for (const m of importers) place(m, -1, boxWidth(labelOf(m)));
  if (more > 0) place(MORE, -1, LAYOUT.moreWidth);
  for (const m of discovered) place(m, layer.get(m), boxWidth(labelOf(m)));

  const routed = [...importers.map((m) => ({ from: m, to: root, implied: false })), ...forward.filter((e) => !e.implied)];
  const ups = new Map();
  const downs = new Map();
  const link = (a, b) => {
    if (!downs.has(a)) downs.set(a, []);
    downs.get(a).push(b);
    if (!ups.has(b)) ups.set(b, []);
    ups.get(b).push(a);
  };
  routed.forEach((e, k) => {
    e.chain = [e.from];
    for (let l = layer.get(e.from) + 1; l < layer.get(e.to); l++) {
      const id = `~${k}~${l}`;
      place(id, l, LAYOUT.dummyWidth);
      e.chain.push(id);
    }
    e.chain.push(e.to);
    for (let i = 1; i < e.chain.length; i++) link(e.chain[i - 1], e.chain[i]);
  });

  // The order within each layer: each box near the boxes its arrows come from,
  // then near those they go to, a few times over (the barycentre heuristic).
  const keys = [...layers.keys()].sort((a, b) => a - b);
  const pos = new Map();
  const index = (l) => {
    const ids = layers.get(l);
    ids.forEach((id, i) => pos.set(id, i - (ids.length - 1) / 2));
  };
  keys.forEach(index);
  const reorder = (l, neighbours) => {
    if (l < 0) return;
    const keyed = layers.get(l).map((id, i) => {
      const ns = neighbours.get(id) || [];
      return { id, i, k: ns.length ? mean(ns.map((n) => pos.get(n))) : pos.get(id) };
    });
    keyed.sort((a, b) => a.k - b.k || a.i - b.i);
    layers.set(l, keyed.map((x) => x.id));
    index(l);
  };
  for (let sweep = 0; sweep < 4; sweep++) {
    keys.slice(1).forEach((l) => reorder(l, ups));
    [...keys].reverse().slice(1).forEach((l) => reorder(l, downs));
  }
  keys.slice(1).forEach((l) => reorder(l, ups));

  // The places: each box over the mean of its neighbours, the order kept and
  // the gaps respected — pushed right in one pass, left in another, and the
  // two averaged, which keeps both.
  const { height: h, rowGap, gap, pad } = LAYOUT;
  const left = new Map();
  for (const l of keys) {
    let x = 0;
    for (const id of layers.get(l)) {
      left.set(id, x);
      x += width.get(id) + gap;
    }
    const shift = -(x - gap) / 2;
    for (const id of layers.get(l)) left.set(id, left.get(id) + shift);
  }
  const centre = (id) => left.get(id) + width.get(id) / 2;
  for (let pass = 0; pass < 10; pass++) {
    const down = pass % 2 === 0;
    for (const l of down ? keys : [...keys].reverse()) {
      const ids = layers.get(l);
      const ns = down ? ups : downs;
      const want = ids.map((id) => {
        const list = ns.get(id) || [];
        return (list.length ? mean(list.map(centre)) : centre(id)) - width.get(id) / 2;
      });
      const a = [];
      ids.forEach((id, i) => {
        a[i] = i ? Math.max(want[i], a[i - 1] + width.get(ids[i - 1]) + gap) : want[i];
      });
      const b = [];
      for (let i = ids.length - 1; i >= 0; i--) {
        b[i] = i < ids.length - 1 ? Math.min(want[i], b[i + 1] - gap - width.get(ids[i])) : want[i];
      }
      ids.forEach((id, i) => left.set(id, (a[i] + b[i]) / 2));
    }
  }
  const minLeft = Math.min(...[...left.values()]);
  for (const [id, x] of left) left.set(id, x - minLeft + pad);
  const top = (id) => pad + keys.indexOf(layer.get(id)) * (h + rowGap);

  const nodes = [];
  for (const l of keys) {
    for (const id of layers.get(l)) {
      if (id.startsWith('~')) continue;
      nodes.push({
        id,
        module: id === MORE ? '' : id,
        label: id === MORE ? '' : labelOf(id),
        status: id === MORE ? '' : id === root && rootStatus ? rootStatus : byModule.has(id) ? statusOf(byModule.get(id)) : MISSING,
        root: id === root,
        more: id === MORE ? more : 0,
        layer: l,
        x: left.get(id),
        y: top(id),
        w: width.get(id),
        h,
      });
    }
  }

  // The arrows: those leaving one box spread along its bottom in the order of
  // where they go, those reaching one along its top in the order they come from.
  const outs = new Map();
  const ins = new Map();
  for (const e of routed) {
    const next = e.chain[1];
    const prev = e.chain[e.chain.length - 2];
    if (!outs.has(e.from)) outs.set(e.from, []);
    outs.get(e.from).push({ e, x: centre(next) });
    if (!ins.has(e.to)) ins.set(e.to, []);
    ins.get(e.to).push({ e, x: centre(prev) });
  }
  const ports = (list, key) => {
    for (const [id, arrows] of list) {
      arrows.sort((a, b) => a.x - b.x);
      arrows.forEach((p, i) => {
        p.e[key] = left.get(id) + (width.get(id) * (i + 1)) / (arrows.length + 1);
      });
    }
  };
  ports(outs, 'outX');
  ports(ins, 'inX');

  const edges = [];
  for (const e of routed) {
    const points = [{ x: e.outX, y: top(e.from) + h }];
    for (const d of e.chain.slice(1, -1)) points.push({ x: centre(d), y: top(d) }, { x: centre(d), y: top(d) + h });
    points.push({ x: e.inX, y: top(e.to) });
    edges.push({ from: e.from, to: e.to, back: false, implied: false, path: routePath(points) });
  }
  for (const e of forward.filter((x) => x.implied)) {
    const path = routePath([{ x: centre(e.from), y: top(e.from) + h }, { x: centre(e.to), y: top(e.to) }]);
    edges.push({ from: e.from, to: e.to, back: false, implied: true, path });
  }
  let loops = 0;
  for (const e of back) {
    const x1 = left.get(e.from) + width.get(e.from);
    const y1 = top(e.from) + h / 2;
    const x2 = left.get(e.to) + width.get(e.to);
    const y2 = top(e.to) + h / 2;
    const out = Math.max(x1, x2) + LAYOUT.loop;
    loops = Math.max(loops, out);
    edges.push({ from: e.from, to: e.to, back: true, implied: false, path: `M${r(x1)},${r(y1)} C${r(out)},${r(y1)} ${r(out)},${r(y2)} ${r(x2)},${r(y2)}` });
  }

  const right = Math.max(...[...left].map(([id, x]) => x + width.get(id)), loops);
  return {
    nodes,
    edges,
    width: Math.ceil(right + pad),
    height: pad * 2 + keys.length * h + (keys.length - 1) * rowGap,
    needs: discovered.length - 1,
    importers: allImporters.length,
    more,
    hidden: hidden.size,
    implied: edges.filter((e) => e.implied).length,
  };
}

const r = (x) => Math.round(x * 10) / 10;

/**
 * The curve through a list of points: down from one box, straight through
 * each layer an arrow crosses, and into the next box from above.
 */
export function routePath(points) {
  if (!Array.isArray(points) || points.length < 2) return '';
  let d = `M${r(points[0].x)},${r(points[0].y)}`;
  for (let i = 1; i < points.length; i++) {
    const a = points[i - 1];
    const b = points[i];
    if (i % 2 === 0) {
      d += ` L${r(b.x)},${r(b.y)}`;
    } else {
      const dy = (b.y - a.y) / 2;
      d += ` C${r(a.x)},${r(a.y + dy)} ${r(b.x)},${r(b.y - dy)} ${r(b.x)},${r(b.y)}`;
    }
  }
  return d;
}

function empty() {
  return { nodes: [], edges: [], width: 0, height: 0, needs: 0, importers: 0, more: 0, hidden: 0, implied: 0 };
}

/** The arrows touching a module, and the modules at their other ends: what a hover lights. */
export function neighbourhood(diagram, id) {
  const edges = new Set();
  const nodes = new Set(id ? [id] : []);
  if (!id) return { nodes, edges };
  (diagram?.edges || []).forEach((e, i) => {
    if (e.from === id || e.to === id) {
      edges.add(i);
      nodes.add(e.from);
      nodes.add(e.to);
    }
  });
  return { nodes, edges };
}
