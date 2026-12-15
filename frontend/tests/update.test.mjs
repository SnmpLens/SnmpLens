// The update banner for a copy a package manager owns (pkg/updater,
// managed.go; utils/updateManager.js).
//
// What fails in silence here: a field Go sends under a name the store does not
// read, which makes every managed copy look like one the updater installs —
// and the banner then offers "Install & restart" over Scoop's or pacman's
// files; a manager Go names that the renderer has no name for; a key no locale
// defines, which svelte-i18n shows as the key itself.
import { readFileSync } from 'node:fs';

import { managerName, managerNames, managedNotice } from '../src/utils/updateManager.js';

const root = new URL('../../', import.meta.url);
const read = (path) => readFileSync(new URL(path, root), 'utf8');

let failures = 0;
const check = (name, ok, extra = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures++;
};

// Go sends what the store reads, under the names it reads them by.
const updater = read('pkg/updater/updater.go');
const info = (updater.match(/type UpdateInfo struct \{([\s\S]*?)\n\}/) || [])[1] || '';
const store = read('frontend/src/stores/updateStore.js');
for (const field of ['managed', 'manager', 'package', 'updateCommand']) {
  check(`UpdateInfo sends "${field}"`, new RegExp('json:"' + field + '[,"]').test(info));
  check(`the store reads info.${field}`, store.includes(`info.${field}`));
}

// Every manager Go names has a name to be shown under.
const managed = read('pkg/updater/managed.go');
const ids = [...managed.matchAll(/\bmanager\w+\s*=\s*"([^"]+)"/g)].map((m) => m[1]);
check('managed.go names its managers', ids.length >= 5, ids.join(' '));
for (const id of ids) {
  check(`"${id}" has a display name`, Object.hasOwn(managerNames, id));
}
check('a Channel the renderer does not know is shown as it was set', managerName('nixpkgs') === 'nixpkgs');

// What the banner says, for each shape Go sends.
const en = JSON.parse(read('frontend/src/i18n/en.json'));
const lookup = (key) => key.split('.').reduce((o, k) => (o ? o[k] : undefined), en);
const cases = [
  ['a copy the updater updates', { available: true, canSelfApply: true }, null],
  ['Scoop', { managed: true, manager: 'scoop', updateCommand: 'scoop update snmplens' },
    { key: 'update.managed.command', values: { manager: 'Scoop' }, command: 'scoop update snmplens' }],
  ['Flathub', { managed: true, manager: 'flathub', updateCommand: 'flatpak update com.snmplens.SnmpLens' },
    { key: 'update.managed.command', values: { manager: 'Flathub' }, command: 'flatpak update com.snmplens.SnmpLens' }],
  ['the AUR', { managed: true, manager: 'pacman', updatePackage: 'snmplens-bin' },
    { key: 'update.managed.package', values: { manager: 'pacman', package: 'snmplens-bin' }, command: '' }],
  ['a Channel with no command', { managed: true, manager: 'nixpkgs' },
    { key: 'update.managed.named', values: { manager: 'nixpkgs' }, command: '' }],
  ['a system directory', { managed: true, manager: '' },
    { key: 'update.managed.system', values: {}, command: '' }],
];
for (const [name, state, want] of cases) {
  const got = managedNotice(state);
  check(name, JSON.stringify(got) === JSON.stringify(want), JSON.stringify(got));
  if (!got) continue;
  const text = lookup(got.key);
  check(`${got.key} is in en.json`, typeof text === 'string');
  const placeholders = [...String(text).matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();
  check(`${got.key} takes the values it is given`,
    JSON.stringify(placeholders) === JSON.stringify(Object.keys(got.values).sort()), placeholders.join(' '));
}

// The banner offers nothing to install for a managed copy.
const banner = read('frontend/src/UpdateBanner.svelte');
const guard = banner.indexOf('{#if !notice}');
const apply = banner.indexOf('updateStore.apply()');
check('the install button is only for a copy the updater updates', guard >= 0 && apply > guard,
  `guard@${guard} apply@${apply}`);
check('the banner shows the command', /<code[^>]*>\{notice\.command\}<\/code>/.test(banner));

if (failures) {
  console.error(`\n${failures} failing`);
  process.exit(1);
}
console.log('\nupdate: all passed');
