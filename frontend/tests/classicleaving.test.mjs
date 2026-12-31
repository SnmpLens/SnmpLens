// The classic window says that it goes each time it is opened, and once: a page loaded
// again, which a restore and a move of the supervision do, is the same opening. Where
// nobody says so — a browser's demo, the pictures of the site — there is nothing to say.
import assert from 'node:assert/strict';
import { leavingToSay } from '../src/utils/classicLeaving.js';

const session = () => {
  const kept = new Map();
  return { getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => kept.set(k, v) };
};

const iface = { running: 'webview', leaving: true, reader: false };
const opened = session();
assert.equal(leavingToSay(iface, opened), iface);
assert.equal(leavingToSay(iface, opened), null, 'said again after the page was loaded again');
assert.equal(leavingToSay(iface, session()), iface, 'the next opening says nothing');

for (const nothing of [null, undefined, {}, { running: 'webview' }, { running: 'native', leaving: false }]) {
  const s = session();
  assert.equal(leavingToSay(nothing, s), null);
  assert.equal(leavingToSay(iface, s), iface, 'having nothing to say was taken for having said it');
}

const refused = { getItem() { throw new Error('no storage'); }, setItem() {} };
assert.equal(leavingToSay(iface, refused), iface);

console.log('classicleaving: all checks passed');
