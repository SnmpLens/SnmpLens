import { writable } from 'svelte/store';
import { normalisePrefs, setSourceOn, moveSource } from '../utils/mibSources';
import * as persist from '../utils/persist.js';

// The sources of MIBs the person asks, and their order (utils/mibSources.js).
// Kept with the interface's documents (utils/persist.js), which a backup
// carries (utils/backupState.js), and given to Go with every search and every
// fetch, which use what they are given rather than the document.

export const MIB_SOURCES_KEY = 'snmplens_mib_sources';

function stored() {
  try {
    return normalisePrefs(JSON.parse(persist.getItem(MIB_SOURCES_KEY) || 'null'));
  } catch (e) {
    return normalisePrefs(null);
  }
}

function keep(prefs) {
  try {
    persist.setItem(MIB_SOURCES_KEY, JSON.stringify(prefs));
  } catch (e) {
    /* kept for this session only */
  }
}

const inner = writable(stored());

function change(fn) {
  inner.update((prefs) => {
    const next = fn(prefs);
    keep(next);
    return next;
  });
}

export const mibSources = {
  subscribe: inner.subscribe,
  setOn(id, on) {
    change((p) => setSourceOn(p, id, on));
  },
  move(sources, id, delta) {
    change((p) => moveSource(p, sources, id, delta));
  },
};
