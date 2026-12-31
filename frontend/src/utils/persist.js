/**
 * The interface's documents — the settings, the MIB selection, favourites,
 * saved queries and the rest of what a person builds up here — kept by Go
 * (internal/app/state.go), one file each beside mibs/, rather than in this
 * webview's localStorage.
 *
 * Because the window SnmpLens draws itself (SnmpLens ui) has no localStorage
 * to read, and both windows must read one truth while both exist
 * (design/native-ui.md). And because localStorage is per WebView profile, which
 * is per executable NAME: a renamed copy or a development build kept settings
 * of its own, where the history, the sessions and the credentials store were
 * already the account's.
 *
 * Every document is read once, before the interface mounts (main.js), and read
 * synchronously from memory after that, which is how the stores have always
 * read localStorage. A document Go does not have yet is taken from
 * localStorage — the migration — and every write goes to both: Go, which is the
 * truth, and localStorage, so that a version from before this one, if somebody
 * goes back to it, finds what was last written.
 *
 * Writes reach Go in the order they were made, the latest value of each
 * document winning, and `flush` waits for them: whatever reloads the page right
 * after writing (a restore) must, or the reload cuts the writes off.
 *
 * Until `loadState` has run — under node, in a test — this is localStorage and
 * nothing else.
 */

/**
 * The documents. Go keeps exactly these (stateKeys in internal/app/state.go,
 * held to this list by tests/persist.test.mjs) and refuses any other key, and a
 * listed key is never read from localStorage directly. The webview's own pixel
 * geometry — the MIB panel's width, the problem table's height — stays in
 * localStorage: it is that window's and no other's.
 */
export const KEYS = [
  'settings',
  'snmplens_saved_queries',
  'snmplens_favorites',
  'snmplens_paths',
  'snmplens_mib_sources',
  'snmplens_mib_view',
  'snmplens_library_sources',
  'snmplens_table_transposed',
  'snmplens.mibEditor.mutedRules',
  'snmpMonitorView',
  // The native window's sizes, in its own units: listed so Go keeps it, and
  // never written here, since this window's pixels stay in localStorage.
  'snmplens_native_layout',
  // The machines the native window's Wake-on-LAN keeps.
  'snmplens_native_wol',
  // The last scans of the native window's IP scanner.
  'snmplens_native_scans',
  // The native window's network maps, and what their devices last said.
  'snmplens_native_maps',
  'snmplens_native_map_seen',
  'snmplens_native_targets_seen',
  // The networks drawn on it that are not there yet.
  'snmplens_native_plans',
  // What is said on it of the cables: their types and their IDs.
  'snmplens_native_cables',
  // The discoveries it does again and again, and what was done of each.
  'snmplens_native_repeats',
  'snmplens_native_repeat_runs',
  'snmplens_native_next_devices',
];

const kept = new Set(KEYS);

/** @type {Map<string, string> | null} what Go holds, once loaded */
let docs = null;
/** @type {{ save: (key: string, value: string) => Promise<any>, remove: (key: string) => Promise<any> } | null} */
let bridge = null;

/** @type {Map<string, string | null>} writes not yet sent; null is a removal */
const pending = new Map();
/** @type {Promise<void> | null} */
let draining = null;

function local() {
  return globalThis.localStorage;
}

function check(key) {
  if (!kept.has(key)) throw new Error(`${key} is not a document the interface keeps`);
}

/**
 * Read every document from Go, once, before anything reads one. Resolves true
 * when they were read, and what only localStorage held is on its way to Go
 * (`flush` says when it is there); false when the window runs on localStorage
 * alone.
 *
 * @param {{ load: () => Promise<Record<string, string> | null>,
 *           save: (key: string, value: string) => Promise<any>,
 *           remove: (key: string) => Promise<any> }} b
 */
export async function loadState(b) {
  let held;
  try {
    held = (await b.load()) || {};
  } catch (e) {
    // This session runs on localStorage alone, as every version before did,
    // rather than not at all; nothing is written to Go that it could not read.
    console.warn('the interface state could not be read; using this window\'s own:', e);
    return false;
  }
  bridge = b;
  docs = new Map();
  for (const key of KEYS) {
    if (typeof held[key] === 'string') {
      docs.set(key, held[key]);
      continue;
    }
    let mine = null;
    try {
      mine = local()?.getItem(key) ?? null;
    } catch {
      // A storage that cannot be read has nothing to hand over.
    }
    if (mine !== null) {
      docs.set(key, mine);
      schedule(key, mine);
    }
  }
  return true;
}

/**
 * The documents this window's localStorage holds otherwise than Go does. They
 * matter once: where a version before 1.12 kept them and the classic window
 * could not open to hand them over before Go had some of its own
 * (InterfaceBringOver in internal/app/bringover.go).
 *
 * @returns {Record<string, string>}
 */
export function earlier() {
  const out = {};
  if (!docs) return out;
  for (const key of KEYS) {
    let mine = null;
    try {
      mine = local()?.getItem(key) ?? null;
    } catch {
      // Nothing to bring from a storage that cannot be read.
    }
    if (mine !== null && mine !== docs.get(key)) out[key] = mine;
  }
  return out;
}

/** @param {string} key */
export function getItem(key) {
  check(key);
  if (docs) return docs.has(key) ? docs.get(key) : null;
  return local()?.getItem(key) ?? null;
}

/**
 * @param {string} key
 * @param {string} value
 */
export function setItem(key, value) {
  check(key);
  value = String(value);
  if (docs) {
    docs.set(key, value);
    schedule(key, value);
  }
  mirror(() => local()?.setItem(key, value));
}

/** @param {string} key */
export function removeItem(key) {
  check(key);
  if (docs) {
    docs.delete(key);
    schedule(key, null);
  }
  mirror(() => local()?.removeItem(key));
}

/** The documents as a Storage, for code written against one (backupState.js). */
export const storage = { getItem, setItem, removeItem };

/** Resolves once every write made so far has reached Go. */
export async function flush() {
  while (draining) await draining;
}

function mirror(write) {
  try {
    write();
  } catch (e) {
    // localStorage full or refused: Go holds the document, which is what
    // the next start reads.
    console.warn('localStorage refused a write:', e);
  }
}

function schedule(key, value) {
  pending.set(key, value);
  kick();
}

function kick() {
  if (draining || !bridge) return;
  draining = drain().finally(() => {
    draining = null;
    // A write made between the loop's end and this callback.
    if (pending.size) kick();
  });
}

async function drain() {
  while (pending.size) {
    const [key, value] = pending.entries().next().value;
    pending.delete(key);
    try {
      if (value === null) await bridge.remove(key);
      else await bridge.save(key, value);
    } catch (e) {
      console.warn(`${key} was not kept:`, e);
    }
  }
}
