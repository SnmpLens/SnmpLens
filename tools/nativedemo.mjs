/**
 * Build SnmpLens for the browser into docs/native-demo/ (design/wasm-demo.md).
 *
 *   node tools/nativedemo.mjs                 # build
 *   node tools/nativedemo.mjs --check         # build, then open it in headless Chrome
 *   node tools/nativedemo.mjs --check --shot shot.png
 *   node tools/nativedemo.mjs --out DIR       # somewhere else than docs/native-demo
 *
 * The application itself, GOOS=js GOARCH=wasm, over what stands in for the
 * operating system in a page: tools/nativedemo/memfs.js for the file system,
 * SQLite's own WebAssembly build for the database (pkg/database/sqlite_js.go),
 * Go's in-memory network for the simulated devices. What it holds when it
 * opens is internal/demo's bench, made by main_js.go.
 *
 * --check serves the result, opens it in Chrome and waits for the bench to be
 * made and the window to draw; anything the page says went wrong — a step of
 * the bench, a panic — fails it.
 */
import { spawn, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync,
} from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { dirname, extname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';

// Copied as bytes: a file of Go's module cache is read-only, and copyFile
// would carry that mode over and refuse the next build.
const copyFileSync = (from, to) => writeFileSync(to, readFileSync(from));

const here = dirname(fileURLToPath(import.meta.url));
const repo = join(here, '..');
const arg = (name) => {
  const i = process.argv.indexOf(name);
  return i === -1 ? undefined : process.argv[i + 1];
};
const out = resolve(arg('--out') || join(repo, 'docs', 'native-demo'));
const sqliteDist = join(repo, 'frontend', 'node_modules', '@sqlite.org', 'sqlite-wasm', 'dist');
if (!existsSync(sqliteDist)) {
  console.error('SQLite\'s WebAssembly build is not installed. Run: cd frontend && npm ci');
  process.exit(1);
}

const goroot = spawnSync('go', ['env', 'GOROOT'], { cwd: repo, encoding: 'utf8' }).stdout.trim();
const goversion = spawnSync('go', ['env', 'GOVERSION'], { cwd: repo, encoding: 'utf8' }).stdout.trim();
if (!goroot) {
  console.error('go is not on the PATH.');
  process.exit(1);
}

console.log('Building SnmpLens for the browser…');
const scratch = mkdtempSync(join(tmpdir(), 'snmplens-wasm-'));
const raw = join(scratch, 'snmplens.wasm');
const toolchain = mendedToolchain(goroot, scratch);
// Without the commit stamped in (-buildvcs=false), the module is a function of
// the sources alone: built again from a commit that changed no Go, it is the
// same file under the same name, and the history does not carry it twice. The
// stamp is what a window and the service compare (remote.BuildID), and a page
// has no service.
const build = spawnSync(toolchain.go, ['build', '-trimpath', '-buildvcs=false', '-ldflags=-s -w', '-o', raw, '.'], {
  cwd: repo,
  stdio: 'inherit',
  env: { ...process.env, GOOS: 'js', GOARCH: 'wasm', ...toolchain.env },
});
if (build.status !== 0) {
  console.error('SnmpLens did not build for the browser.');
  process.exit(1);
}

const bytes = readFileSync(raw);
const packed = gzipSync(bytes, { level: 9 });
// Named by what it holds: the page asks module.json, which is never cached,
// which module to fetch, so a new one is never answered from an old cache.
const name = `snmplens.${createHash('sha256').update(bytes).digest('hex').slice(0, 12)}.wasm.gz`;

mkdirSync(join(out, 'sqlite'), { recursive: true });
for (const f of readdirSync(out)) {
  if (/^snmplens\..*\.wasm\.gz$/.test(f) && f !== name) rmSync(join(out, f));
}
writeFileSync(join(out, name), packed);
writeFileSync(join(out, 'module.json'), `${JSON.stringify({
  module: name, size: packed.length, raw: bytes.length, go: goversion,
}, null, 2)}\n`);
for (const f of ['index.html', 'memfs.js', 'start.js']) copyFileSync(join(here, 'nativedemo', f), join(out, f));
// wasm_exec.js is the toolchain's half of the module's imports: the one that
// built it, never another.
copyFileSync(join(goroot, 'lib', 'wasm', 'wasm_exec.js'), join(out, 'wasm_exec.js'));
// Whose header sends its reader to Go's licence, published beside it.
copyFileSync(join(goroot, 'LICENSE'), join(out, 'wasm_exec.LICENSE'));
const sqliteFiles = readdirSync(sqliteDist).filter((f) => /\.(mjs|js|wasm)$/.test(f) && f !== 'node.mjs');
rmSync(join(out, 'sqlite'), { recursive: true, force: true });
mkdirSync(join(out, 'sqlite'));
for (const f of [...sqliteFiles, 'LICENSE.md']) copyFileSync(join(sqliteDist, f), join(out, 'sqlite', f));
writable(scratch);
rmSync(scratch, { recursive: true, force: true });

const mb = (n) => `${(n / 1048576).toFixed(1)} MB`;
console.log(`docs: ${out}\n  ${name}: ${mb(packed.length)} (${mb(bytes.length)} decompressed), built by ${goversion}`);


/* --- the toolchain, mended ---------------------------------------------- */

// Go 1.26 hashes a map's keys in 32 bits on Wasm (runtime/alg.go, trimHash),
// and a map of more than 896 entries picks its table by the hash's top bits —
// but interhash and nilinterhash return the seed whole, 64 bits, for a nil
// interface. Looking a nil key up in a map[any] that large reads past the end
// of the table's directory: "memory access out of bounds", and the module is
// gone. Gio does exactly that for every area without a handler
// (io/input/pointer.go, handlers[n.tag]), in any window with 897 handlers or
// more. Go 1.24 and 1.25 are right; 1.26.0 to 1.26.12 are not. It is
// golang/go#83042, fixed on master for Go 1.28 by the same two lines
// (f2858e6, "runtime: trim nil interface hashes on wasm").
//
// Until the toolchain go.mod names has the fix, the module is built by a copy
// of it whose two lines trim the seed as every other hash is trimmed. A
// toolchain that does not have the defect is used as it is.
function mendedToolchain(root, dir) {
  const go = join(root, 'bin', process.platform === 'win32' ? 'go.exe' : 'go');
  const alg = join(root, 'src', 'runtime', 'alg.go');
  const text = readFileSync(alg, 'utf8');
  const sites = ['\tif tab == nil {\n\t\treturn h\n\t}', '\tif t == nil {\n\t\treturn h\n\t}'];
  if (!text.includes('func trimHash(') || !sites.every((site) => text.includes(site))) {
    return { go, env: {} };
  }
  console.log(`  ${goversion} returns an untrimmed hash for a nil interface on Wasm: building with a mended copy`);
  const copy = join(dir, 'go');
  cpSync(root, copy, { recursive: true });
  writable(copy);
  let mended = text;
  for (const site of sites) mended = mended.replace(site, site.replace('return h', 'return trimHash(h)'));
  writeFileSync(join(copy, 'src', 'runtime', 'alg.go'), mended);
  return {
    go: join(copy, 'bin', process.platform === 'win32' ? 'go.exe' : 'go'),
    env: { GOROOT: copy, GOTOOLCHAIN: 'local' },
  };
}

// writable lets a copy of Go's read-only module cache be written and removed.
function writable(dir) {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) {
      chmodSync(p, 0o755);
      writable(p);
    } else if (e.isFile()) {
      chmodSync(p, statSync(p).mode | 0o200);
    }
  }
}

/* --- the check, in Chrome ------------------------------------------------ */

async function check() {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const MIME = {
    '.html': 'text/html; charset=utf-8',
    '.js': 'text/javascript; charset=utf-8',
    '.mjs': 'text/javascript; charset=utf-8',
    '.json': 'application/json; charset=utf-8',
    '.wasm': 'application/wasm',
    '.gz': 'application/gzip',
    '.png': 'image/png',
  };
  // The page reaches up into ../assets for its icons, as it does on the site.
  const docs = dirname(out);
  const server = createServer((req, res) => {
    const path = decodeURIComponent(req.url.split('?')[0]);
    const file = join(docs, path.endsWith('/') ? `${path}index.html` : path);
    if (!file.startsWith(docs)) {
      res.writeHead(404).end('not found');
      return;
    }
    try {
      const body = readFileSync(file);
      res.writeHead(200, { 'Content-Type': MIME[extname(file)] || 'application/octet-stream' });
      res.end(body);
    } catch {
      res.writeHead(404).end('not found');
    }
  });
  const port = await new Promise((r) => server.listen(0, '127.0.0.1', () => r(server.address().port)));

  const chrome = [
    process.env.CHROME, '/usr/bin/google-chrome', '/usr/bin/google-chrome-stable', '/usr/bin/chromium',
    '/usr/bin/chromium-browser', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  ].find((p) => p && existsSync(p));
  if (!chrome) {
    console.error('No Chrome to check it in. Set CHROME.');
    process.exit(1);
  }
  const profile = mkdtempSync(join(tmpdir(), 'snmplens-check-'));
  // Gio draws through WebGL: SwiftShader gives a headless Chrome one.
  const child = spawn(chrome, [
    '--headless=new', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--no-first-run', '--lang=en-US',
    '--no-default-browser-check', `--user-data-dir=${profile}`, '--remote-debugging-port=0',
    '--window-size=1400,900', 'about:blank',
    // A group of its own, so that the end of the check ends every process
    // Chrome started, which go on writing into the profile otherwise.
  ], { stdio: ['ignore', 'ignore', 'pipe'], detached: process.platform !== 'win32' });
  let tail = '';
  child.stderr.on('data', (c) => { tail = (tail + c).slice(-4000); });

  const said = [];
  let failed = '';
  try {
    const ws = await debuggerUrl(profile);
    const cdp = await new CDP(ws).open();
    cdp.on('Runtime.consoleAPICalled', (p) => {
      said.push(p.args.map((a) => a.value ?? a.description ?? '').join(' '));
    });
    cdp.on('Runtime.exceptionThrown', (p) => {
      said.push(`exception: ${p.exceptionDetails.exception?.description || p.exceptionDetails.text}`);
    });
    await cdp.send('Runtime.enable');
    await cdp.send('Page.enable');
    const url = `http://127.0.0.1:${port}/${out.slice(docs.length + 1)}/`;
    const open = async () => {
      const t0 = Date.now();
      await cdp.send('Page.navigate', { url });
      const deadline = Date.now() + 180000;
      while (Date.now() < deadline) {
        if (await cdp.value('globalThis.snmplensStarted === true && !!document.querySelector("canvas")')) break;
        const status = await cdp.value('document.getElementById("status")?.textContent || ""');
        if (/could not start|has stopped/.test(status)) throw new Error(status);
        await sleep(250);
      }
      if (!await cdp.value('globalThis.snmplensStarted === true')) throw new Error('the bench was never made');
      console.log(`  started and drawn in ${((Date.now() - t0) / 1000).toFixed(1)} s`);
    };
    await open();
    if (await cdp.value('globalThis.snmplensBenchMade') !== true) throw new Error('a first visit did not make the bench');
    // A few frames more, for the window to draw what the bench holds.
    await sleep(3000);
    const screen = async () => (await cdp.send('Page.captureScreenshot', { format: 'png' })).data;
    const shot = arg('--shot');
    let before = await screen();
    if (shot) {
      writeFileSync(shot, Buffer.from(before, 'base64'));
      console.log(`  ${shot}`);
    }
    const wrong = () => said.filter((l) => l.startsWith('demo:') || /panic|fatal error|exception:/.test(l));
    // Every tab is opened, as a visitor opens them: what broke the module the
    // first time was the Monitor's first frame (see mendedToolchain), and the
    // window had drawn the bench without a word before it. The tabs are
    // clicked where the bar draws them in a 1400x900 window in English — the
    // keyboard's shortcuts reach Gio in a page only while a field has the
    // focus — and a click that changes nothing on screen means the bar moved.
    // Network folds the MIB panel, 320 wide, into its rail of 44, and the bar
    // moves with it: the tab after it is clicked where it then is.
    for (const [tab, x] of [['SNMP Traps', 555], ['History', 715], ['Monitor', 808], ['Dashboard', 924],
      ['Network', 1050], ['Events', 1155 - (320 - 44)], ['MIB', 1275], ['SNMP Operations', 405]]) {
      for (const type of ['mousePressed', 'mouseReleased']) {
        await cdp.send('Input.dispatchMouseEvent', { type, x, y: 70, button: 'left', clickCount: 1 });
      }
      await sleep(1500);
      if (wrong().length) throw new Error(`opening ${tab}, the page said:\n${wrong().join('\n')}`);
      const now = await screen();
      if (now === before) throw new Error(`clicking ${tab} at ${x},70 changed nothing: has the tab bar moved?`);
      before = now;
    }
    console.log('  every tab opened');
    if (wrong().length) throw new Error(`the page said:\n${wrong().join('\n')}`);

    // What a visitor leaves is kept: the page is opened again, over what the
    // first visit wrote, and finds the bench it left rather than making one.
    // The database is written back into its file within five seconds of a
    // change (pkg/database/sqlite_js.go), and the files kept every two.
    await sleep(6000);
    await cdp.value('globalThis.fs.keep.flush().then(() => true)');
    said.length = 0;
    await open();
    const cfg = '/home/demo/.config/SnmpLens';
    const kept = await cdp.value(`(() => ({
      made: globalThis.snmplensBenchMade,
      files: globalThis.snmplensKept,
      devices: JSON.parse(globalThis.fs.readText('${cfg}/simulator.json')).devices.length,
      database: globalThis.fs.readText('${cfg}/monitoring.db').length,
    }))()`);
    if (kept?.made !== false) throw new Error('opened again, the page made the bench again');
    if (!(kept.files > 0) || kept.devices !== 8 || !(kept.database > 0)) {
      throw new Error(`opened again, the page did not find what it left: ${JSON.stringify(kept)}`);
    }
    await sleep(3000);
    if (wrong().length) throw new Error(`opened again, the page said:\n${wrong().join('\n')}`);
    console.log(`  opened again over what it left: ${kept.files} files and directories, ${kept.devices} devices, a database of ${kept.database} bytes`);
    cdp.close();
  } catch (err) {
    failed = err.message;
  } finally {
    // Chrome writes into its profile until it is gone, its helpers too:
    // removed under them, the directory is not empty again by the time rm
    // reaches its end. So the whole group is ended, and waited for.
    const gone = child.exitCode !== null ? null : new Promise((r) => child.once('exit', r));
    try {
      if (process.platform === 'win32') child.kill('SIGKILL');
      else process.kill(-child.pid, 'SIGKILL');
    } catch {
      // Already gone.
    }
    await gone;
    server.close();
    try {
      rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 300 });
    } catch (err) {
      // The verdict is the page's; a temporary profile left behind is not.
      console.warn(`  could not remove ${profile}: ${err.message}`);
    }
  }
  if (failed) {
    console.error(`The browser build does not work: ${failed}`);
    if (said.length) console.error(`What the page said:\n${said.slice(-40).join('\n')}`);
    if (tail.trim() && !said.length) console.error(`Chrome said:\n${tail.trim()}`);
    process.exit(1);
  }
  console.log('  checked: the bench is made and the window draws');

  async function debuggerUrl(dir) {
    const file = join(dir, 'DevToolsActivePort');
    const until = Date.now() + 60000;
    while (Date.now() < until) {
      if (existsSync(file)) {
        const p = parseInt(readFileSync(file, 'utf8').split('\n')[0], 10);
        try {
          const list = await fetch(`http://127.0.0.1:${p}/json/list`).then((r) => r.json());
          const page = list.find((t) => t.type === 'page' && t.webSocketDebuggerUrl);
          if (page) return page.webSocketDebuggerUrl;
        } catch { /* not serving yet */ }
      }
      await sleep(120);
    }
    throw new Error(`Chrome never listened${tail ? `; it said:\n${tail}` : ''}`);
  }
}

// The DevTools protocol, as tools/editorcheck.mjs speaks it, with events.
class CDP {
  constructor(url) {
    this.url = url;
    this.next = 1;
    this.pending = new Map();
    this.handlers = new Map();
  }

  open() {
    return new Promise((resolveOpen, reject) => {
      this.ws = new WebSocket(this.url);
      this.ws.addEventListener('open', () => resolveOpen(this));
      this.ws.addEventListener('error', () => reject(new Error(`cannot reach ${this.url}`)));
      this.ws.addEventListener('message', (ev) => {
        const msg = JSON.parse(ev.data);
        if (msg.method) {
          const handler = this.handlers.get(msg.method);
          if (typeof handler === 'function') handler(msg.params);
          return;
        }
        const p = this.pending.get(msg.id);
        if (!p) return;
        this.pending.delete(msg.id);
        if (msg.error) p.reject(new Error(`${p.method}: ${msg.error.message}`));
        else p.resolve(msg.result);
      });
    });
  }

  on(method, f) { this.handlers.set(method, f); }

  send(method, params = {}) {
    const id = this.next++;
    return new Promise((resolveSend, reject) => {
      this.pending.set(id, { resolve: resolveSend, reject, method });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  async value(expression) {
    const r = await this.send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
    return r?.result?.value;
  }

  close() { this.ws.close(); }
}

// Last, once CDP above is initialised.
if (process.argv.includes('--check')) await check();
