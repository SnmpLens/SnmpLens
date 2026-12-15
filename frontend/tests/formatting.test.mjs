// A value is formatted by its SNMP type, and only a type that carries a number
// is grouped: an OCTET STRING of digits — a serial number, a name — is text,
// and was written "12,345" while every other text was left as it came.
import { formatBySnmpType } from '../src/utils/formatting.js';

let failed = 0;
function check(value, type, want) {
  const got = formatBySnmpType(value, type);
  if (got !== want) {
    console.error(`FAIL  formatBySnmpType(${JSON.stringify(value)}, ${type}): ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    failed++;
  }
}

const grouped = (12345).toLocaleString();
check(12345, 'Counter32', grouped);
check(12345, 'Gauge32', grouped);
check('12345', 'Counter64', grouped);
check(-12345, 'Integer', (-12345).toLocaleString());
check(9999, 'Counter32', null);
check('12345', 'OctetString', null);
check('12345', 'ObjectDescription', null);
check('10.0.0.1', 'IPAddress', null);
check(12345, undefined, null);
check(8640123, 'TimeTicks', `1d 0h 0m 1s (${(8640123).toLocaleString()})`);

if (failed) {
  process.exit(1);
}
console.log('PASS  only the numeric SNMP types are grouped');
