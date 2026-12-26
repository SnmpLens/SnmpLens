/**
 * Runs a Go test binary built for the browser under Node, with what the page
 * gives SnmpLens: SQLite's WebAssembly build as globalThis.sqlite3
 * (pkg/database/sqlite_js.go). Node's own file system stands in for memfs.js.
 *
 *   GOOS=js GOARCH=wasm go test -c -o storage.test.wasm ./pkg/storage
 *   node tools/nativedemo/gotest.mjs storage.test.wasm -test.v
 *
 * Run it from the package's directory, as go test runs a test: the tests read
 * their testdata relative to it.
 */
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { spawnSync } from 'node:child_process';
import { fileURLToPath, pathToFileURL } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const [wasm, ...args] = process.argv.slice(2);
if (!wasm) {
  console.error('usage: node tools/nativedemo/gotest.mjs TEST.wasm [-test.flags]');
  process.exit(2);
}
const goroot = spawnSync('go', ['env', 'GOROOT'], { cwd: path.join(here, '..', '..'), encoding: 'utf8' }).stdout.trim();
const sqlite = path.join(here, '..', '..', 'frontend', 'node_modules', '@sqlite.org', 'sqlite-wasm', 'dist', 'node.mjs');
if (!fs.existsSync(sqlite)) {
  console.error('SQLite\'s WebAssembly build is not installed. Run: cd frontend && npm ci');
  process.exit(1);
}

globalThis.fs = fs;
globalThis.path = path;
createRequire(import.meta.url)(path.join(goroot, 'lib', 'wasm', 'wasm_exec.js'));
const { default: sqlite3InitModule } = await import(pathToFileURL(sqlite).href);
globalThis.sqlite3 = await sqlite3InitModule();

const go = new Go();
go.argv = [wasm, ...args];
go.env = { TMPDIR: process.env.TMPDIR || '/tmp', HOME: process.env.HOME || '/tmp', PATH: process.env.PATH || '' };
go.exit = process.exit;
const { instance } = await WebAssembly.instantiate(fs.readFileSync(wasm), go.importObject);
// A test binary that returns without calling exit has deadlocked: say so, as
// wasm_exec_node.js does.
process.on('exit', (code) => {
  if (code === 0 && !go.exited) {
    go._pendingEvent = { id: 0 };
    go._resume();
  }
});
await go.run(instance);
