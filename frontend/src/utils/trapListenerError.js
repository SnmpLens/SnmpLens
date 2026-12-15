// What the Traps tab says when the trap listener could not open its port.
//
// Go reads the cause from the system's error (pkg/snmp/binderror.go) and sends
// it with the "trapError" event: every failure used to read as the system's own
// sentence, and the journal's as "port N is taken" whatever it was — which on
// Linux, where a port below 1024 is refused for want of a privilege, sent the
// operator looking for a program that was not there. A cause this list does not
// name is said with the system's error, as before.
//
// tests/trapbind.test.mjs holds this list to the causes Go declares, and each
// to a key in en.json.
export const BIND_CAUSES = ['taken', 'privileged', 'reserved'];

const KEYS = {
  taken: 'traps.bind.taken',
  privileged: 'traps.bind.privileged',
  reserved: 'traps.bind.reserved',
};

/**
 * @param {(key: string, opts?: object) => string} t  svelte-i18n's formatter
 * @param {unknown} detail  the event's payload: { port, cause, error }
 */
export function trapListenerMessage(t, detail) {
  if (detail && typeof detail === 'object') {
    const d = /** @type {{ port?: number, cause?: string, error?: string }} */ (detail);
    const key = KEYS[d.cause];
    if (key) return t(key, { values: { port: d.port } });
    return t('traps.listenerError', { values: { error: d.error ?? '' } });
  }
  return t('traps.listenerError', { values: { error: detail } });
}
