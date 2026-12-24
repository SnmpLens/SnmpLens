// A computed value (pkg/calc) is stored as a reading whose OID is a key,
// `calc:<id>`. The native window makes them; this one draws what a session
// already has, and must not call it by its key or look for its rate.

const PREFIX = 'calc:';

export const isCalc = (oid) => String(oid || '').startsWith(PREFIX);

// What each key is called. The same port of two devices has two names and one
// key: both are kept, since either alone would be wrong for the other.
const names = new Map();

/** Remember what a session's computed values are called; returns their keys. */
export function rememberCalcs(calcs) {
  return (calcs || []).map(({ key, name, formula, unit }) => {
    if (!names.has(key)) names.set(key, new Set());
    names.get(key).add((name || formula) + (unit ? ` (${unit})` : ''));
    return key;
  });
}

export const calcName = (key) => [...(names.get(key) || [key])].join(' / ');

const FIELD = { raw: 'value', delta: 'delta', rate: 'rate', latency: 'responseTimeMs' };

/**
 * The field of a reading a mode shows. A computed value has no change and no
 * rate of its own: it is its value in every mode but the response time.
 */
export function fieldFor(oid, mode) {
  return isCalc(oid) && mode !== 'latency' ? 'value' : FIELD[mode] || 'value';
}

/**
 * calc.Unavailable: the device has no such value — a port with no speed, a
 * disk of no size — which is not a failure to read it.
 */
export const isUnavailable = (error) =>
  error === 'divides by zero' || /: noSuch(Instance|Object)$/.test(error || '');
