import { writable } from 'svelte/store';

// A request to open the MIB finder (mib/MibFinder.svelte) on an OID — from a
// walk's row, a GET's result, the MIB panel — which the shell answers. The
// sibling of treeRequest: one value in a store is less machinery than an event
// forwarded through three components. The stamp makes the same OID asked for
// twice a second request.
export const mibFindRequest = writable(null);

/** Open the finder on `oid`, or empty to type one. */
export function findMibOf(oid = '') {
  mibFindRequest.set({ oid: String(oid || ''), stamp: Date.now() });
}
