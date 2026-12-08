// The MIB finder's decisions, apart from the component so they are tested
// under node (tests/mibfinder.test.mjs).
//
// Go answers "which module defines this OID" from the index SnmpLens embeds
// (MibIndexFind, internal/app/mibworkshop.go) and fetches one (MibIndexFetch).
// What is decided here is where the question is offered and what a fetch
// achieved.

/**
 * Whether an OID's details (ResolveOids) say no loaded MIB names it down to an
 * object: the place to offer "find its MIB". A walk's or a GET's OID is an
 * instance, and an instance of an object the MIBs know carries its syntax.
 * Details not there yet offer nothing, or every row would flash the button.
 */
export function namedShortOfAnObject(info) {
  return !!info && !info.syntax;
}

/** How many arcs a dotted OID has; 0 for none. */
export function depthOf(oid) {
  const s = String(oid || '').replace(/^\./, '');
  return s ? s.split('.').length : 0;
}

/**
 * What a fetch did for the OID: 'deeper' when the loaded MIBs now name it
 * further down than before it, else 'same' — the module came and does not
 * define the OID, which is then what no source does (design/mib-workshop.md,
 * step 4).
 */
export function fetchOutcome(before, after) {
  return depthOf(after?.at) > depthOf(before?.at) ? 'deeper' : 'same';
}

/** Why a file was not fetched, as pkg/mibfetch says it. */
export const PROBLEM_REASONS = ['network', 'status', 'size', 'checksum', 'source'];

/** The locale key's suffix for a fetch problem's reason. */
export function problemKey(reason) {
  return PROBLEM_REASONS.includes(reason) ? reason : 'network';
}
