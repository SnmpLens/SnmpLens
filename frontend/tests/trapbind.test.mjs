// Why the trap listener could not open its port is decided in Go and said in
// the renderer, and the two meet at a word: the cause pkg/snmp reads from the
// system's error (BindTaken, BindPrivileged, BindReserved in pkg/netaddr) and
// the "trapError" event carries. A cause Go adds and the renderer does not name
// falls back to the system's sentence — no wrong message, but the one the cause
// exists to replace. And a key no locale answers renders as the key itself:
// svelte-i18n falls back silently.
//
// So: every cause Go declares is one utils/trapListenerError.js names, with a
// key in en.json that says the port — and the message for each is the one
// shown.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

const root = new URL('../../', import.meta.url).pathname.replace(/^[/]([A-Za-z]:)/, '$1');
const en = JSON.parse(readFileSync(join(root, 'frontend', 'src', 'i18n', 'en.json'), 'utf8'));
const { BIND_CAUSES, trapListenerMessage } = await import(
  pathToFileURL(join(root, 'frontend', 'src', 'utils', 'trapListenerError.js')).href);

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

const go = readFileSync(join(root, 'pkg', 'netaddr', 'bindcause.go'), 'utf8');
const declared = [...go.matchAll(/^\s*Bind\w+\s*=\s*"(\w+)"/gm)].map((m) => m[1]);
check('Go declares the causes this test reads', declared.length >= 3, declared.join(', '));

for (const cause of declared) {
  check(`the renderer names Go's cause "${cause}"`, BIND_CAUSES.includes(cause));
  const msg = en.traps?.bind?.[cause];
  check(`en.json says traps.bind.${cause}`, typeof msg === 'string');
  check(`traps.bind.${cause} says the port`, typeof msg === 'string' && msg.includes('{port}'));
}
for (const cause of BIND_CAUSES) {
  check(`"${cause}" is a cause Go declares`, declared.includes(cause));
}

// A formatter that shows which key it was asked for, and with what.
const t = (key, opts) => `${key}:${JSON.stringify(opts?.values ?? {})}`;
check('a known cause is said by its key, with the port',
  trapListenerMessage(t, { port: 162, cause: 'privileged', error: 'listen udp :162: bind: permission denied' })
    === 'traps.bind.privileged:{"port":162}');
check('an unknown cause is said with the system\'s error',
  trapListenerMessage(t, { port: 162, cause: '', error: 'bind: something else' })
    === 'traps.listenerError:{"error":"bind: something else"}');
check('a bare string is still said', trapListenerMessage(t, 'boom') === 'traps.listenerError:{"error":"boom"}');

if (failures) {
  console.error(`\n${failures} failure(s)`);
  process.exit(1);
}
console.log('\nall passed');
