// The interface's documents are Go's (internal/app/state.go) and reach the
// stores through utils/persist.js. Three things hold that together and none of
// them fails anywhere else:
//
// - the two lists of documents are one list: a key the renderer keeps and Go
//   refuses is a setting that is lost at every start, with a warning in a
//   console nobody reads;
// - no store reads a listed document from localStorage directly: localStorage is
//   per executable name, and a store reading it would show one copy's settings
//   while every other store showed the account's;
// - what persist.js does: Go wins over localStorage, a document Go lacks is
//   handed over once, writes reach Go in order with the latest winning, and a
//   Go that cannot be read leaves the window on localStorage rather than on
//   nothing.
import assert from 'node:assert/strict';
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const src = join(here, '..', 'src');
const persistURL = pathToFileURL(join(src, 'utils', 'persist.js')).href;
let failures = 0;
let instance = 0;

async function check(name, fn) {
  try {
    await fn();
    console.log(`ok   ${name}`);
  } catch (e) {
    failures++;
    console.log(`FAIL ${name}\n     ${e.message}`);
  }
}

// A fresh module each time: persist.js holds what it loaded.
const fresh = () => import(`${persistURL}?${++instance}`);

function memoryStorage(init = {}) {
  const m = new Map(Object.entries(init));
  return {
    m,
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k),
  };
}

function fakeGo(held = {}) {
  const calls = [];
  return {
    calls,
    held,
    load: async () => ({ ...held }),
    save: async (k, v) => {
      await new Promise((r) => setTimeout(r, 1));
      calls.push(['save', k, v]);
      held[k] = v;
    },
    remove: async (k) => {
      calls.push(['remove', k]);
      delete held[k];
    },
  };
}

await check("Go's list of documents is the renderer's", async () => {
  const go = readFileSync(join(here, '..', '..', 'internal', 'app', 'state.go'), 'utf8');
  const block = go.match(/var stateKeys = map\[string\]bool\{([\s\S]*?)\n\}/);
  assert.ok(block, 'stateKeys not found in state.go');
  const goKeys = [...block[1].matchAll(/"([^"]+)":\s*true/g)].map((m) => m[1]).sort();
  const { KEYS } = await fresh();
  assert.deepEqual([...KEYS].sort(), goKeys);
});

await check('no store reads a document from localStorage directly', async () => {
  const { KEYS } = await fresh();
  const walk = (d, out = []) => {
    for (const n of readdirSync(d)) {
      const p = join(d, n);
      if (statSync(p).isDirectory()) walk(p, out);
      else if (/\.(js|svelte)$/.test(n) && n !== 'persist.js') out.push(p);
    }
    return out;
  };
  const found = [];
  for (const file of walk(src)) {
    const text = readFileSync(file, 'utf8');
    for (const m of text.matchAll(/localStorage\.(?:getItem|setItem|removeItem)\(\s*([^,)]+)/g)) {
      let key = m[1].trim();
      const literal = key.match(/^['"`](.*)['"`]$/);
      if (literal) key = literal[1];
      else {
        const decl = text.match(new RegExp(`const\\s+${key}\\s*=\\s*['"]([^'"]+)['"]`));
        if (decl) key = decl[1];
      }
      if (KEYS.includes(key)) found.push(`${file.slice(src.length + 1)}: ${key}`);
    }
  }
  assert.deepEqual(found, []);
});

await check('before it is loaded, it is localStorage', async () => {
  globalThis.localStorage = memoryStorage({ settings: '{"a":1}' });
  const p = await fresh();
  assert.equal(p.getItem('settings'), '{"a":1}');
  p.setItem('snmplens_favorites', '[]');
  assert.equal(globalThis.localStorage.getItem('snmplens_favorites'), '[]');
});

await check('Go wins, and what Go lacks is handed over once', async () => {
  globalThis.localStorage = memoryStorage({
    settings: '{"from":"this window"}',
    snmplens_favorites: '["x"]',
    snmplens_panel_width: '300',
  });
  const go = fakeGo({ settings: '{"from":"go"}' });
  const p = await fresh();
  // Read: what follows may rely on the hand-over (main.js, app.HandOverDue).
  assert.equal(await p.loadState(go), true);
  assert.equal(p.getItem('settings'), '{"from":"go"}');
  assert.equal(p.getItem('snmplens_favorites'), '["x"]');
  await p.flush();
  assert.deepEqual(go.calls, [['save', 'snmplens_favorites', '["x"]']]);
  // The window's own copy is left as it was: another copy's settings, which
  // going back to that copy finds again.
  assert.equal(globalThis.localStorage.getItem('settings'), '{"from":"this window"}');
  // And offered, for a hand-over that came late: what Go took is not.
  assert.deepEqual(p.earlier(), { settings: '{"from":"this window"}' });
});

await check('writes reach Go in order, the latest of each winning, and flush waits', async () => {
  globalThis.localStorage = memoryStorage();
  const go = fakeGo();
  const p = await fresh();
  await p.loadState(go);
  p.setItem('settings', '1');
  p.setItem('snmplens_paths', 'a');
  p.setItem('settings', '2');
  p.setItem('settings', '3');
  p.removeItem('snmplens_paths');
  assert.equal(p.getItem('settings'), '3');
  assert.equal(p.getItem('snmplens_paths'), null);
  await p.flush();
  assert.deepEqual(go.held, { settings: '3' });
  // The first write was on its way; the two after it are one.
  assert.deepEqual(go.calls.filter((c) => c[1] === 'settings').map((c) => c[2]), ['1', '3']);
  assert.deepEqual(go.calls.filter((c) => c[1] === 'snmplens_paths'), [['remove', 'snmplens_paths']]);
  // Mirrored, for a version from before.
  assert.equal(globalThis.localStorage.getItem('settings'), '3');
  // A write made while flushing is waited for too.
  p.setItem('snmplens_mib_view', 'editor');
  const done = p.flush();
  p.setItem('snmplens_mib_view', 'library');
  await done;
  assert.equal(go.held.snmplens_mib_view, 'library');
});

await check('a Go that cannot be read leaves the window on localStorage', async () => {
  globalThis.localStorage = memoryStorage({ settings: '{"mine":1}' });
  const go = fakeGo();
  go.load = async () => { throw new Error('unreadable'); };
  const warn = console.warn;
  console.warn = () => {};
  const p = await fresh();
  try {
    // Not read, so nothing was handed over: the start must not end as if it had.
    assert.equal(await p.loadState(go), false);
  } finally {
    console.warn = warn;
  }
  assert.equal(p.getItem('settings'), '{"mine":1}');
  p.setItem('settings', '{"mine":2}');
  await p.flush();
  assert.deepEqual(go.calls, []);
  assert.equal(globalThis.localStorage.getItem('settings'), '{"mine":2}');
});

await check('a bridge that answers nothing — the screenshot fixtures — is an empty Go', async () => {
  globalThis.localStorage = memoryStorage({ settings: '{"seeded":1}' });
  const p = await fresh();
  await p.loadState({ load: async () => null, save: async () => null, remove: async () => null });
  assert.equal(p.getItem('settings'), '{"seeded":1}');
});

await check('a key that is not a document is refused', async () => {
  const p = await fresh();
  assert.throws(() => p.getItem('_snmplens_ek'));
  assert.throws(() => p.setItem('../monitoring.db', 'x'));
});

if (failures) {
  console.log(`\n${failures} failed`);
  process.exit(1);
}
console.log('\nall passed');
