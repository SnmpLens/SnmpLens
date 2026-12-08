// The vendor an OID or a device belongs to, from IANA's registry
// (pkg/enterprise), as the renderer shows it.
//
// Two things fail in silence here. A field the renderer reads and Go does not
// send is undefined, and every place that shows a vendor shows nothing — which
// is exactly what it shows for an OID outside enterprises, so nobody would
// notice. And a vendor shown in Anonymous Mode names the make of the device
// the operator was masking.
import { readFileSync } from 'node:fs';

import { oidLabel, trapLabel } from '../src/utils/vendor.js';

const root = new URL('../../', import.meta.url);
const read = (path) => readFileSync(new URL(path, root), 'utf8');

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

// Go sends `vendor` on every struct the renderer reads it from.
for (const [file, struct] of [
  ['pkg/mib/service.go', 'OidDetails'],
  ['pkg/mib/service.go', 'OidInfo'],
  ['pkg/snmp/discovery.go', 'DiscoveryResult'],
  ['pkg/topology/topology.go', 'Node'],
  ['internal/app/preset.go', 'DeviceIdentity'],
]) {
  const src = read(file);
  const body = (src.match(new RegExp(`type ${struct} struct \\{([\\s\\S]*?)\\n\\}`)) || [])[1] || '';
  check(`${struct} sends "vendor"`, /\bVendor\s+string\s+`json:"vendor,omitempty"`/.test(body));
}

// An OID's label: the vendor stands where "enterprises" would.
check('the vendor before the MIB name', oidLabel({ name: 'enterprises', vendor: 'ciscoSystems' }) === 'ciscoSystems');
check('the MIB name when there is no vendor', oidLabel({ name: 'sysDescr' }) === 'sysDescr');
check('nothing for nothing', oidLabel(null) === '' && oidLabel({}) === '');

const oid = '1.3.6.1.4.1.9.9.41.2.0.1';
check('a trap no MIB names says whose, with its OID',
  trapLabel({ name: 'enterprises', vendor: 'ciscoSystems' }, oid) === `ciscoSystems · ${oid}`);
check('a trap a MIB names is its name', trapLabel({ name: 'linkDown' }, '1.3.6.1.6.3.1.1.5.3') === 'linkDown');
check('a trap nothing names is its OID', trapLabel({ name: '' }, oid) === oid && trapLabel(null, oid) === oid);

// Wherever a device's identity is shown with its vendor, Anonymous Mode
// reaches the vendor too (maskVendor is tested in anonymous.test.mjs).
for (const [file, masked] of [
  ['frontend/src/DiscoveryPanel.svelte', /\$anonMode \? maskVendor\(r\.vendor\)/],
  ['frontend/src/network/TopologyMap.svelte', /\$anonMode \? maskVendor\(byId\[selected\]\.vendor\)/],
  ['frontend/src/TargetManager.svelte', /\$anonMode \? \$_\('targets\.presetDeviceMasked'\) : \[identity\.vendor/],
]) {
  check(`${file.split('/').pop()} masks the vendor`, masked.test(read(file)));
}

if (failures) {
  console.error(`\n${failures} failing`);
  process.exit(1);
}
console.log('\nvendor: all passed');
