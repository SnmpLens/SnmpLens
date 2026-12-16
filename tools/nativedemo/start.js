// Starts SnmpLens in the page (design/wasm-demo.md): SQLite's WebAssembly
// build first, since the application opens its database as it starts, then the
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
  let bytes = new Blob(chunks);
  const head = new Uint8Array(await bytes.slice(0, 2).arrayBuffer());
  // A server that sent it with Content-Encoding: gzip has had the browser
  // decompress it already.
  if (head[0] === 0x1f && head[1] === 0x8b) {
    say('Decompressing…');
    bytes = await new Response(bytes.stream().pipeThrough(new DecompressionStream('gzip'))).blob();
  }
  return bytes.arrayBuffer();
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
  const m = await (await fetch('module.json', { cache: 'no-cache' })).json();
  say('Starting SQLite…');
  globalThis.sqlite3 = await sqlite3InitModule();
  say(`Downloading SnmpLens (${(m.size / 1048576).toFixed(1)} MB)…`);
  const wasm = await fetchModule(m);
  say('Starting SnmpLens…');
  const go = new Go();
  go.argv = ['snmplens'];
  // The configuration directory is the in-memory file system's (memfs.js);
  // the language is the browser's.
  go.env = {
    HOME: '/home/demo',
    TMPDIR: '/tmp',
    LANG: (navigator.language || 'en').replace('-', '_') + '.UTF-8',
  };
  globalThis.fs.mkdirSync('/tmp');
  globalThis.fs.mkdirSync('/home/demo');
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
