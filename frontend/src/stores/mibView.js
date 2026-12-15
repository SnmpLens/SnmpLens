import { writable } from 'svelte/store';
import { requestTab } from './tabRequest';
import * as persist from '../utils/persist.js';

// Which view the MIB tab shows: the Library (the modules) or the Editor (one
// file's text). Remembered, so that the tab opens where it was left.
//
// A store rather than the tab's own state because the shell mounts a tab with
// `{#if activeTab === …}`, which destroys it on every switch, and because
// other screens ask for a view: the import report's and the Library's "open
// in the editor", the settings' "open the Library".

export const MIB_VIEW_KEY = 'snmplens_mib_view';
export const VIEWS = ['library', 'editor'];

function stored() {
  try {
    const v = persist.getItem(MIB_VIEW_KEY);
    return VIEWS.includes(v) ? v : 'library';
  } catch (e) {
    return 'library';
  }
}

export const mibView = writable(stored());

mibView.subscribe((v) => {
  try {
    persist.setItem(MIB_VIEW_KEY, v);
  } catch (e) {
    /* kept for this session only */
  }
});

/** Show the MIB tab at a view. */
export function showMibView(view) {
  mibView.set(VIEWS.includes(view) ? view : 'library');
  requestTab('mib');
}

// Whether the Library searches the sources' modules too, beside the
// library's: remembered like the view. Off, the list is what this machine has.
export const LIBRARY_SOURCES_KEY = 'snmplens_library_sources';

export const librarySearchesSources = writable((() => {
  try {
    return persist.getItem(LIBRARY_SOURCES_KEY) === 'true';
  } catch (e) {
    return false;
  }
})());

librarySearchesSources.subscribe((on) => {
  try {
    persist.setItem(LIBRARY_SOURCES_KEY, on ? 'true' : 'false');
  } catch (e) {
    /* kept for this session only */
  }
});

// A module asked for in the Library, from anywhere. Stamped and never
// cleared, as treeRequest is: the Library reads it when it mounts, which is
// after the request when the tab was elsewhere.
export const libraryRequest = writable(null);

let seq = 0;

/**
 * Open the Library at a module, at a search, or at the modules in a state;
 * `sources` searches the sources too (the finder asks so), and leaves the
 * person's choice alone when it is not given.
 */
export function openInLibrary({ module = '', text = '', state = '', sources = undefined } = {}) {
  if (typeof sources === 'boolean') librarySearchesSources.set(sources);
  libraryRequest.set({ module, text: text || module, state, seq: ++seq });
  showMibView('library');
}

let claimedSeq = 0;

/**
 * The request not yet acted on, once: the Library mounts again on every
 * visit to the tab, and must not search again for what it was asked a visit
 * ago.
 */
export function claimLibraryRequest(request) {
  if (!request || request.seq <= claimedSeq) return null;
  claimedSeq = request.seq;
  return request;
}
