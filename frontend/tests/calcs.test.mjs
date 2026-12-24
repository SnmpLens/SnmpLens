// This window draws the computed values a session has and makes none. What it
// must not do is show one as something it is not: by its key, as a rate it has
// none of, in octets because its name says "bytes", or as a failure when the
// device simply has no such value.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { calcName, fieldFor, isCalc, isUnavailable, rememberCalcs } from '../src/utils/calcs.js';
import { inferUnit } from '../src/utils/snmpUnits.js';
import { stateText } from '../src/utils/stateColour.js';

const root = new URL('../../', import.meta.url).pathname.replace(/^[/]([A-Za-z]:)/, '$1');
const go = readFileSync(join(root, 'pkg', 'calc', 'calc.go'), 'utf8');

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

const goString = (name) => new RegExp(`\\b${name}\\s*=\\s*"([^"]+)"`).exec(go)?.[1];

const key = goString('keyPrefix') + '0011223344.3';
check('a key is told from an OID as Go tells it', isCalc(key) && !isCalc('1.3.6.1.2.1.1.3.0') && !isCalc(undefined));

const kept = rememberCalcs([{ key, name: 'Gi0/3 Inbound use', formula: '1.3.6.1/2', unit: '%' }, { key: 'calc:aa', formula: '1.3.6.1 * 2' }]);
check('a session computes what Go says it computes', kept.join() === `${key},calc:aa` && rememberCalcs(undefined).length === 0);
check('a value is called by its name, with its unit', calcName(key) === 'Gi0/3 Inbound use (%)', calcName(key));
check('one without a name is called by its formula', calcName('calc:aa') === '1.3.6.1 * 2');
rememberCalcs([{ key, name: 'ge-0/0/3 Inbound use', formula: '1.3.6.1/2', unit: '%' }]);
check('the same port of two devices keeps both names', calcName(key) === 'Gi0/3 Inbound use (%) / ge-0/0/3 Inbound use (%)', calcName(key));

for (const mode of ['raw', 'delta', 'rate']) check(`a computed value is its value in ${mode}`, fieldFor(key, mode) === 'value');
check('and its response time in latency', fieldFor(key, 'latency') === 'responseTimeMs');
check('a counter keeps its rate', fieldFor('1.3.6.1.2.1.2.2.1.10.1', 'rate') === 'rate');

const t = (k) => k;
check('its name is not read as an object’s', inferUnit('Bytes in use (%)', goString('Type'), 'raw', t).format(42.25) === '42.3 ', inferUnit('Bytes in use (%)', goString('Type'), 'raw', t).format(42.25));
check('a cell shows a decimal of it', stateText({ oid: key, value: 0.4212 }, {}) === '0.4');

check('a division by zero is no failure', isUnavailable(goString('DividesByZero')));
for (const suffix of [...go.matchAll(/HasSuffix\(text, "([^"]+)"\)/g)].map((m) => m[1])) {
  check(`nor is "…${suffix}"`, isUnavailable('1.3.6.1.2.1.31.1.1.1.6.3' + suffix));
}
check('a timeout is one', !isUnavailable('1.3.6.1: request timeout') && !isUnavailable(null));

process.exit(failures ? 1 : 0);
