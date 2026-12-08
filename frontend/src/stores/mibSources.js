import { writable } from 'svelte/store';
import { normalisePrefs, setSourceOn, moveSource } from '../utils/mibSources';

// The sources of MIBs the person asks, and their order (utils/mibSources.js).
// Kept in localStorage, which a backup carries (utils/backupState.js), and
// given to Go with every search and every fetch: Go holds nothing of it.

export const MIB_SOURCES_KEY = 'snmplens_mib_sources';

function stored() {
  try {
    return normalisePrefs(JSON.parse(localStorage.getItem(MIB_SOURCES_KEY) || 'null'));
  } catch (e) {
    return normalisePrefs(null);
  }
}

function keep(prefs) {
  try {
    localStorage.setItem(MIB_SOURCES_KEY, JSON.stringify(prefs));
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
