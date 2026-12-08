// Whose an OID is when no loaded MIB says.
//
// Go sends `vendor` with an OID's details when the OID is under enterprises
// (1.3.6.1.4.1) and no loaded MIB names its place below it (pkg/mib, vendorOf):
// the organisation IANA assigned the enterprise number to, from the registry
// SnmpLens embeds (pkg/enterprise). Every such OID is otherwise named
// "enterprises", which is true of all of them and says nothing; the vendor at
// least says whose MIB is missing.

/** The label an OID is shown under: its vendor, else its MIB name, else ''. */
export function oidLabel(info) {
  if (!info) return '';
  return info.vendor || info.name || '';
}

/**
 * A trap's headline from its snmpTrapOID's details: the name a MIB gives it,
 * or its vendor beside the OID — the vendor alone does not say which trap.
 */
export function trapLabel(details, oid) {
  if (details?.vendor) return `${details.vendor} · ${oid}`;
  return details?.name || oid;
}
