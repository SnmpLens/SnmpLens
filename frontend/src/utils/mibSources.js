// The sources of MIBs the person asks (Settings → MIB → Sources), and in what
// order: kept by the renderer with its settings and given to Go with every
// question (MibSourcePrefs, internal/app/mibsources.go).
//
// Both lists are absent-means-yes, as Go reads them: a source neither names is
// asked, after those the order names — so a source a newer index adds is on,
// and switching one off is written on purpose. Pure, and tested under node
// (tests/mibsources.test.mjs).

/** The preferences as stored, made safe to read: two lists of IDs. */
export function normalisePrefs(raw) {
  const ids = (v) => (Array.isArray(v) ? [...new Set(v.filter((x) => typeof x === 'string' && x))] : []);
  return { order: ids(raw?.order), off: ids(raw?.off) };
}

/**
 * The index's sources in the order they are asked — those the preferences
 * name first, the rest in the index's order — each with whether it is on.
 */
export function orderedSources(sources, prefs) {
  const list = Array.isArray(sources) ? sources : [];
  const p = normalisePrefs(prefs);
  const place = new Map(p.order.map((id, i) => [id, i]));
  const off = new Set(p.off);
  return list
    .map((s, i) => ({ ...s, on: !off.has(s.id), rank: place.has(s.id) ? place.get(s.id) : p.order.length + i }))
    .sort((a, b) => a.rank - b.rank)
    .map(({ rank, ...s }) => s);
}

/** The preferences with a source switched on or off. */
export function setSourceOn(prefs, id, on) {
  const p = normalisePrefs(prefs);
  const off = p.off.filter((x) => x !== id);
  return { order: p.order, off: on ? off : [...off, id] };
}

/**
 * The preferences with a source moved up (delta -1) or down (+1) among the
 * index's sources. The whole order is written, so what is shown is what Go
 * reads.
 */
export function moveSource(prefs, sources, id, delta) {
  const p = normalisePrefs(prefs);
  const ids = orderedSources(sources, p).map((s) => s.id);
  const from = ids.indexOf(id);
  const to = from + delta;
  if (from < 0 || to < 0 || to >= ids.length) return p;
  ids.splice(to, 0, ids.splice(from, 1)[0]);
  return { order: ids, off: p.off };
}

/** How many of the index's sources the preferences ask. */
export function askedCount(sources, prefs) {
  return orderedSources(sources, prefs).filter((s) => s.on).length;
}

/**
 * What the settings say of a source's object names (MibSymbolsState in
 * internal/app/mibsymbols.go): the state to show, and which actions apply.
 * Go decides the state; this only reads it.
 */
export function symbolsView(state) {
  const kind = ['kept', 'setAside', 'unpublished'].includes(state?.state) ? state.state : 'absent';
  return {
    kind,
    mb: megabytes(state?.size),
    canDownload: kind !== 'kept' || !!state?.older,
    canRemove: kind === 'kept' || kind === 'setAside',
  };
}

/** Bytes in megabytes (2^20), one decimal: what a person compares with a download. */
export function megabytes(bytes) {
  return Math.round((Number(bytes) || 0) / 104857.6) / 10;
}
