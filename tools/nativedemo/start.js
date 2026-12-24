// Starts SnmpLens in the page (design/wasm-demo.md): what the visitor left
// here on a visit before, put back into the file system; SQLite's WebAssembly
// build, since the application opens its database as it starts; then the
// application itself, fetched compressed with its progress shown and
// decompressed by the browser.
import sqlite3InitModule from './sqlite/index.mjs';

const status = document.getElementById('status');
const bar = document.getElementById('bar');
const loading = document.getElementById('loading');

function say(text) { status.textContent = text; }

async function fetchModule(m) {
  const res = await fetch(m.module);
  if (!res.ok || !res.body) throw new Error(`${m.module}: ${res.status} ${res.statusText}`);
  // Counted as it arrives, against the size the build wrote down: a server
  // that compresses on the way gives no length worth reading.
  const reader = res.body.getReader();
  const chunks = [];
  let got = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    chunks.push(value);
    got += value.length;
    bar.style.width = `${Math.min(100, (got / m.size) * 100).toFixed(1)}%`;
  }
  // Kept in the page's memory and never in a Blob: Chrome puts a large one on
  // disk, and with little of it free refuses to read it back, which stopped the
  // demo at "Failed to fetch".
  const bytes = new Uint8Array(got);
  let at = 0;
  for (const c of chunks) {
    bytes.set(c, at);
    at += c.length;
  }
  // A server that sent it with Content-Encoding: gzip has had the browser
  // decompress it already.
  if (bytes[0] !== 0x1f || bytes[1] !== 0x8b) return bytes.buffer;
  say('Decompressing…');
  return new Response(new Response(bytes).body.pipeThrough(new DecompressionStream('gzip'))).arrayBuffer();
}

// Gio draws through WebGL. A browser that has it switched off — no GPU it
// trusts, and no software fallback offered — would download the whole module
// to show a blank page: it is told before, and offered the classic window,
// which needs nothing of the kind.
function hasWebGL() {
  const canvas = document.createElement('canvas');
  try {
    return !!(canvas.getContext('webgl2') || canvas.getContext('webgl'));
  } catch {
    return false;
  }
}

// keeping is the right to keep what changes in this browser: one tab holds it,
// as one window holds an account's data on the desktop. Two tabs writing the
// same store would each write over the other. Resolves to false when another
// tab holds it.
function keeping() {
  if (!navigator.locks) return Promise.resolve(true);
  return new Promise((resolve) => {
    navigator.locks.request('snmplens-demo', { ifAvailable: true }, (lock) => {
      resolve(!!lock);
      // Held until the page goes.
      return lock ? new Promise(() => {}) : undefined;
    });
  });
}

// another is said when another tab keeps the demo: this one runs without
// keeping anything, once the visitor says so.
function another() {
  say('SnmpLens is open in another tab of this browser, which keeps what you change.');
  const go = document.createElement('button');
  go.type = 'button';
  go.textContent = 'Open it here without keeping anything';
  status.after(go);
  return new Promise((resolve) => go.addEventListener('click', () => { go.remove(); resolve(); }, { once: true }));
}

// HOME is the directory the application's files are under: its configuration
// directory, and the folders the file picker copies in.
const HOME = '/home/demo';

async function start() {
  if (!hasWebGL()) {
    loading.classList.add('failed');
    say('This browser has WebGL switched off, and the native window draws with it.');
    const link = document.createElement('a');
    link.href = '../demo.html#classic';
    link.target = '_top';
    link.textContent = 'Open the classic window instead';
    status.after(link);
    return;
  }
  globalThis.fs.mkdirSync('/tmp');
  globalThis.fs.mkdirSync(HOME);
  // What a visit before left is put back before anything reads it. A
  // browser that keeps nothing (storage switched off) runs the demo as it
  // comes, and says so on the console.
  let keep = false;
  globalThis.snmplensKept = 0;
  if (await keeping()) {
    try {
      globalThis.snmplensKept = await globalThis.fs.keep.open(HOME);
      keep = true;
    } catch (err) {
      console.warn('SnmpLens: this browser keeps nothing between visits', err);
    }
  } else {
    await another();
  }
  // Starting over forgets what was kept and starts again from the bench;
  // demo.html's button asks it. A tab that keeps nothing simply starts again.
  globalThis.snmplensStartOver = async () => {
    if (keep) await globalThis.fs.keep.forget();
    location.reload();
  };
  const m = await (await fetch('module.json', { cache: 'no-cache' })).json();
  say(globalThis.snmplensKept ? 'Starting SQLite, with what you left here…' : 'Starting SQLite…');
  globalThis.sqlite3 = await sqlite3InitModule();
  say(`Downloading SnmpLens (${(m.size / 1048576).toFixed(1)} MB)…`);
  const wasm = await fetchModule(m);
  say('Starting SnmpLens…');
  const go = new Go();
  go.argv = ['snmplens'];
  // The configuration directory is the in-memory file system's (memfs.js);
  // the language is the browser's.
  go.env = {
    HOME,
    TMPDIR: '/tmp',
    LANG: (navigator.language || 'en').replace('-', '_') + '.UTF-8',
  };
  const { instance } = await WebAssembly.instantiate(wasm, go.importObject);
  // The window draws its first frame some moments after the module starts;
  // the canvas it draws on is added to the page by Gio.
  const watch = new MutationObserver(() => {
    if (document.querySelector('canvas')) {
      loading.classList.add('done');
      setTimeout(() => loading.remove(), 400);
      watch.disconnect();
    }
  });
  watch.observe(document.body, { childList: true, subtree: true });
  if (keep) globalThis.fs.keep.start();
  go.run(instance).then(() => {
    say('SnmpLens has stopped. Reload the page to start it again.');
    loading.classList.remove('done');
    document.body.appendChild(loading);
  });
}

start().catch((err) => {
  console.error(err);
  say(`SnmpLens could not start: ${err.message}`);
  loading.classList.add('failed');
});
