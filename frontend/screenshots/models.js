/**
 * The models a simulated device can be made from, as Go lists them
 * (simulator.Models): read from the files they are, pkg/simulator/devices, so
 * that the pictures and the demo show the ones there are. The scenes are built
 * under node, by the vite configurations and the tools, never in the page.
 */
import { readFileSync, readdirSync } from 'node:fs';

const goDir = new URL('../../pkg/simulator/', import.meta.url);
const read = (name) => readFileSync(new URL(name, goDir), 'utf8');

/** The categories, in the order the models are offered in. */
const categories = [...(read('custom.go').match(/customCategories = \[\]string\{([^}]*)\}/)?.[1] || '').matchAll(/"([^"]+)"/g)]
  .map((m) => m[1]);
/** The model a new device is made from. */
const first = 'linux-server';

const link = [
  { name: 'linkDown', oid: '.1.3.6.1.6.3.1.1.5.3' },
  { name: 'linkUp', oid: '.1.3.6.1.6.3.1.1.5.4' },
];

/** What a device of the file sends by itself besides: a link that goes, when one may. */
const sent = (file) => [
  { name: 'coldStart', oid: '.1.3.6.1.6.3.1.1.5.1' },
  { name: 'warmStart', oid: '.1.3.6.1.6.3.1.1.5.2' },
  ...(file.notifications || []).map((n) => ({ name: n.name, oid: `.${n.oid.replace(/^\./, '')}` })),
  ...((file.interfaces || []).some((i) => typeof i.up === 'string') ? link : []),
  { name: 'authenticationFailure', oid: '.1.3.6.1.6.3.1.1.5.5' },
];

function model(file) {
  // One that cannot be chosen, always four fans, is no field of the editor's.
  const params = (file.parameters || []).filter((p) => p.count === undefined)
    .map((p) => ({ name: p.id, label: p.name, min: p.min, max: p.max, default: p.default }));
  const said = [file.name, file.description, ...params.map((p) => p.label)];
  const texts = Object.fromEntries(Object.entries(file.translations || {}).map(([lang, words]) =>
    [lang, Object.fromEntries(said.filter((s) => words[s]).map((s) => [s, words[s]]))]));
  return { id: file.id, category: file.category, custom: false, name: file.name, description: file.description, params, texts, notifications: sent(file) };
}

export function shippedModels() {
  return readdirSync(new URL('devices/', goDir)).filter((f) => f.endsWith('.json'))
    .map((f) => model(JSON.parse(read(`devices/${f}`))))
    .sort((a, b) => categories.indexOf(a.category) - categories.indexOf(b.category)
      || (b.id === first) - (a.id === first) || (a.name < b.name ? -1 : 1));
}
