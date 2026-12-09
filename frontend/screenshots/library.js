/**
 * The MIB Library's fixtures: one library a Cisco shop has, the modules the
 * sources hold beside it, and the answers Go would give over them.
 *
 * Shared by the scenes (screenshots/scenes.js), which pin the answers a still
 * needs, and by the stub bridge's computed answers (bridge/dynamic.js), which
 * search them as Go does for every scene that pins nothing — the browser demo
 * above all, whose Library would otherwise list nothing and find nothing.
 */

/**
 * The MIB Library over a library a Cisco shop has: the standard MIBs, Cisco's
 * own, one vendor file that fails, one switched off, and the modules that are
 * imported and nobody has — one a source of the index holds, one none does.
 */
const MIB_FOLDER = 'C:\\Users\\Public\\AppData\\Roaming\\SnmpLens\\mibs';
const libraryRow = (module, state, extra = {}) => ({
  module, state, file: extra.builtin ? undefined : (extra.file || module), folder: extra.builtin ? undefined : MIB_FOLDER,
  importedBy: 0, copies: [], ...extra,
});
const okVerdict = { level: 'ok', count: 0 };
export const LIBRARY_ROWS = [
  libraryRow('CISCO-PROCESS-MIB', 'loaded', { file: 'CISCO-PROCESS-MIB.my', verdict: okVerdict, root: '1.3.6.1.4.1.9.9.109', vendor: 'ciscoSystems',
    copies: [{ source: 'cisco', sourceName: 'Cisco', path: 'v2/CISCO-PROCESS-MIB.my', errors: 0 },
      { source: 'librenms', sourceName: 'LibreNMS', path: 'mibs/cisco/CISCO-PROCESS-MIB', errors: 0 }] }),
  libraryRow('CISCO-SMI', 'loaded', { file: 'CISCO-SMI.my', verdict: okVerdict, root: '1.3.6.1.4.1.9', vendor: 'ciscoSystems', importedBy: 4 }),
  libraryRow('CISCO-TC', 'loaded', { file: 'CISCO-TC.my', verdict: okVerdict, root: '1.3.6.1.4.1.9.1.1', vendor: 'ciscoSystems', importedBy: 3 }),
  libraryRow('CISCO-MEMORY-POOL-MIB', 'error', { file: 'CISCO-MEMORY-POOL-MIB.my', root: '1.3.6.1.4.1.9.9.48', vendor: 'ciscoSystems',
    verdict: { level: 'error', count: 2, detail: 'ciscoMemoryPoolUtilizationEntry: unknown type CiscoMemoryPoolUtil' } }),
  libraryRow('CISCO-ENTITY-VENDORTYPE-OID-MIB', 'index', { file: undefined, folder: undefined, importedBy: 1, vendor: 'ciscoSystems', root: '1.3.6.1.4.1.9.12.3',
    copies: [{ source: 'cisco', sourceName: 'Cisco', path: 'v2/CISCO-ENTITY-VENDORTYPE-OID-MIB.my', errors: 0 }] }),
  libraryRow('ACME-POE-MIB', 'failed', { file: 'acme-poe.mib', root: '', verdict: { level: 'failed', count: 1, detail: 'line 87: expected OBJECT-TYPE' } }),
  libraryRow('ENTITY-MIB', 'loaded', { verdict: okVerdict, root: '1.3.6.1.2.1.47', importedBy: 2 }),
  libraryRow('HOST-RESOURCES-MIB', 'loaded', { verdict: okVerdict, root: '1.3.6.1.2.1.25' }),
  libraryRow('IF-MIB', 'loaded', { verdict: okVerdict, root: '1.3.6.1.2.1.31', importedBy: 5 }),
  libraryRow('IP-MIB', 'loaded', { verdict: okVerdict, root: '1.3.6.1.2.1.48', importedBy: 1 }),
  libraryRow('OLD-ROUTER-MIB', 'off', { file: 'old-router.txt', verdict: { level: 'warning', count: 3 } }),
  libraryRow('RFC1155-SMI', 'builtin', { builtin: true, importedBy: 1 }),
  libraryRow('RFC-1212', 'builtin', { builtin: true, importedBy: 1 }),
  libraryRow('SNMPv2-MIB', 'loaded', { verdict: okVerdict, root: '1.3.6.1.6.3.1', importedBy: 2 }),
  libraryRow('SNMPv2-SMI', 'loaded', { verdict: okVerdict, root: '0.0', importedBy: 14 }),
  libraryRow('SNMPv2-TC', 'loaded', { verdict: okVerdict, root: '1.3.6.1.6.3.1.1.4', importedBy: 12 }),
  libraryRow('ACME-SMI', 'missing', { file: undefined, folder: undefined, importedBy: 1 }),
];
export const LIBRARY_PAGE = {
  rows: LIBRARY_ROWS,
  total: LIBRARY_ROWS.length,
  counts: { loaded: 10, error: 1, failed: 1, off: 1, builtin: 2, index: 1, missing: 1 },
  asked: 4,
};
export const LIBRARY_MODULE = {
  row: LIBRARY_ROWS[0],
  identity: {
    language: 'SMIv2',
    organization: 'Cisco Systems, Inc.',
    contactInfo: 'Cisco Systems\nCustomer Service\n\nPostal: 170 W Tasman Drive\nSan Jose, CA  95134\nUSA\n\nTel: +1 800 553-NETS',
    description: 'The MIB module to describe active system processes.',
    lastUpdated: '201105060000Z',
    revisions: [
      { date: '201105060000Z', description: 'Added cpmCPUMemoryHCUsed and cpmCPUMemoryHCFree, the 64-bit counterparts of the memory objects.' },
      { date: '200811100000Z', description: 'Added cpmCPUTotal5minRev, cpmCPUTotal1minRev and cpmCPUTotal5secRev.' },
      { date: '200602250000Z', description: 'Added the CPU threshold table.' },
      { date: '199801010000Z', description: 'Initial version of this MIB module.' },
    ],
    root: '1.3.6.1.4.1.9.9.109',
    objects: 61,
    tables: 4,
    notifications: 2,
    types: 0,
  },
  imports: ['CISCO-SMI', 'ENTITY-MIB', 'SNMP-FRAMEWORK-MIB', 'SNMPv2-CONF', 'SNMPv2-SMI', 'SNMPv2-TC'],
  importedBy: [],
  subtrees: ['1.3.6.1.4.1.9.9.109'],
};

/**
 * MibDependencyGraph's answer around that module, as Go gives it: one row per
 * module with what it imports and what imports it. ENTITY-MIB brings two
 * modules of its own, one of them switched off.
 */
export const LIBRARY_GRAPH = (() => {
  const imports = {
    'CISCO-PROCESS-MIB': ['CISCO-SMI', 'ENTITY-MIB', 'SNMP-FRAMEWORK-MIB', 'SNMPv2-CONF', 'SNMPv2-SMI', 'SNMPv2-TC'],
    'CISCO-SMI': ['SNMPv2-SMI'],
    'ENTITY-MIB': ['SNMPv2-SMI', 'SNMPv2-TC', 'SNMPv2-CONF', 'SNMP-FRAMEWORK-MIB', 'IANA-ENTITY-MIB', 'UUID-TC-MIB'],
    'SNMP-FRAMEWORK-MIB': ['SNMPv2-SMI', 'SNMPv2-TC', 'SNMPv2-CONF'],
    'IANA-ENTITY-MIB': ['SNMPv2-SMI', 'SNMPv2-TC'],
    'UUID-TC-MIB': ['SNMPv2-SMI', 'SNMPv2-TC'],
    'SNMPv2-CONF': ['SNMPv2-SMI'],
    'SNMPv2-TC': ['SNMPv2-SMI'],
    'SNMPv2-SMI': [],
  };
  return Object.entries(imports).map(([module, list]) => ({
    module, file: module, imports: list, present: true, loaded: module !== 'UUID-TC-MIB', builtIn: false,
    importedBy: Object.keys(imports).filter((m) => imports[m].includes(module)),
  }));
})();

/**
 * The Library searching the sources too, "CISCO-ENTITY" typed: modules no file
 * of the library declares and Cisco's repository and LibreNMS hold. Go answers
 * MibModuleInfo for the module clicked, so the scene does too, by its argument.
 */
const sourceRow = (module, root, extra = {}) => libraryRow(module, 'index', {
  file: undefined, folder: undefined, vendor: 'ciscoSystems', root,
  copies: [{ source: 'cisco', sourceName: 'Cisco', path: `v2/${module}.my`, errors: 0 },
    { source: 'librenms', sourceName: 'LibreNMS', path: `mibs/cisco/${module}`, errors: 0 }],
  ...extra,
});
export const SOURCES_ROWS = [
  sourceRow('CISCO-ENTITY-ALARM-MIB', '1.3.6.1.4.1.9.9.138'),
  sourceRow('CISCO-ENTITY-ASSET-MIB', '1.3.6.1.4.1.9.9.92'),
  sourceRow('CISCO-ENTITY-EXT-MIB', '1.3.6.1.4.1.9.9.195'),
  sourceRow('CISCO-ENTITY-FRU-CONTROL-MIB', '1.3.6.1.4.1.9.9.117'),
  sourceRow('CISCO-ENTITY-QFP-MIB', '1.3.6.1.4.1.9.9.715'),
  sourceRow('CISCO-ENTITY-SENSOR-MIB', '1.3.6.1.4.1.9.9.91'),
  sourceRow('CISCO-ENTITY-VENDORTYPE-OID-MIB', '1.3.6.1.4.1.9.12.3', { importedBy: 1 }),
];
export const SOURCES_PAGE = {
  rows: SOURCES_ROWS,
  total: SOURCES_ROWS.length,
  counts: { index: SOURCES_ROWS.length },
  indexBuilt: '2026-12-09T01:16:20Z',
  asked: 4,
};
export const SOURCES_MODULE_INFO = {
  byFirstArgument: Object.fromEntries(SOURCES_ROWS.map((row) => [row.module, {
    row,
    imports: ['CISCO-SMI', 'ENTITY-MIB', 'SNMP-FRAMEWORK-MIB', 'SNMPv2-CONF', 'SNMPv2-SMI', 'SNMPv2-TC'],
    importedBy: [],
    subtrees: [row.root],
  }])),
  otherwise: LIBRARY_MODULE,
};

/**
 * The Library finding modules by what they define: "temperature" typed with
 * the sources on and Cisco's object names downloaded. Go's own answer
 * (MibLibrarySearch, MibModuleInfo) over the index of 2026-12-09 and the
 * symbols published with it — three modules named after the word, then
 * thirty-seven found by an object, of which the first page shows these — not a
 * picture of what it might say.
 */
const SYMBOL_ROWS = [
  {"module": "CISCO-TEMPERATURE-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.870", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-TEMPERATURE-MIB.my", "errors": 0}]},
  {"module": "HILLSTONE-TEMPERATURE-MIB", "state": "index", "root": "1.3.6.1.4.1.28557.2.28.1", "vendor": "Hillstone Networks Inc", "importedBy": 0, "copies": [{"source": "librenms", "sourceName": "LibreNMS", "path": "mibs/hillstone/HILLSTONE-TEMPERATURE-MIB", "errors": 2}]},
  {"module": "WRI-TEMPERATURE-MIB", "state": "index", "root": "1.3.6.1.4.1.3807.1.8012", "vendor": "Wuhan Research Institute of Posts and Telecommunications", "importedBy": 0, "copies": [{"source": "librenms", "sourceName": "LibreNMS", "path": "mibs/fiberhome/WRI-TEMPERATURE-MIB", "errors": 0}]},
  {"module": "ASYNCOS-MAIL-MIB", "state": "index", "root": "1.3.6.1.4.1.15497.1.1.1", "vendor": "IronPort Systems, Inc.", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/ASYNCOS-MAIL-MIB.txt", "errors": 0}, {"source": "librenms", "sourceName": "LibreNMS", "path": "mibs/cisco/ASYNCOS-MAIL-MIB", "errors": 0}, {"source": "pysnmp", "sourceName": "pysnmp's MIB corpus", "path": "asn1/ASYNCOS-MAIL-MIB", "errors": 0}], "symbol": {"name": "temperatureEntry", "oid": "1.3.6.1.4.1.15497.1.1.1.9.1", "more": 4}},
  {"module": "AIRESPACE-WIRELESS-MIB", "state": "index", "root": "1.3.6.1.4.1.14179.2", "vendor": "Airespace, Inc (formerly 'Black Storm Networks')", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/AIRESPACE-WIRELESS-MIB.my", "errors": 6}, {"source": "netdisco", "sourceName": "netdisco-mibs", "path": "cisco/AIRESPACE-WIRELESS-MIB.my", "errors": 6}, {"source": "librenms", "sourceName": "LibreNMS", "path": "mibs/cisco/AIRESPACE-WIRELESS-MIB", "errors": 6}, {"source": "pysnmp", "sourceName": "pysnmp's MIB corpus", "path": "asn1/AIRESPACE-WIRELESS-MIB", "errors": 6}], "symbol": {"name": "bsnOperatingTemperatureEnvironment", "oid": "1.3.6.1.4.1.14179.2.3.1.12", "more": 7}},
  {"module": "CISCO-WAN-3G-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.661", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-WAN-3G-MIB.my", "errors": 0}, {"source": "netdisco", "sourceName": "netdisco-mibs", "path": "cisco/CISCO-WAN-3G-MIB.my", "errors": 0}, {"source": "librenms", "sourceName": "LibreNMS", "path": "mibs/cisco/CISCO-WAN-3G-MIB", "errors": 0}, {"source": "pysnmp", "sourceName": "pysnmp's MIB corpus", "path": "asn1/CISCO-WAN-3G-MIB", "errors": 0}], "symbol": {"name": "c3gModemTemperature", "oid": "1.3.6.1.4.1.9.9.661.1.1.1.12", "more": 1}},
  {"module": "CISCO-ACCESS-ENVMON-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.61", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-ACCESS-ENVMON-MIB.my", "errors": 0}, {"source": "netdisco", "sourceName": "netdisco-mibs", "path": "cisco/CISCO-ACCESS-ENVMON-MIB.my", "errors": 0}, {"source": "pysnmp", "sourceName": "pysnmp's MIB corpus", "path": "asn1/CISCO-ACCESS-ENVMON-MIB", "errors": 0}], "symbol": {"name": "caemTemperatureNotification", "oid": "1.3.6.1.4.1.9.9.61.2.0.1"}},
  {"module": "CAT2600-MIB", "state": "index", "root": "1.3.6.1.4.1.9", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v1/CAT2600-MIB.my", "errors": 1}, {"source": "netdisco", "sourceName": "netdisco-mibs", "path": "cisco/CAT2600-MIB.my", "errors": 1}, {"source": "pysnmp", "sourceName": "pysnmp's MIB corpus", "path": "asn1/CAT2600-MIB", "errors": 1}], "symbol": {"name": "cat2600TsSysTemperature", "oid": "1.3.6.1.4.1.9.1.111.1.2.1.2.11"}},
  {"module": "VIPTELA-WWAN", "state": "index", "root": "1.3.6.1.4.1.41916.16", "vendor": "vIPtela Inc.", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "sdwan/controller/20.12/VIPTELA-WWAN.mib", "errors": 0}, {"source": "librenms", "sourceName": "LibreNMS", "path": "mibs/viptela/VIPTELA-WWAN", "errors": 0}], "symbol": {"name": "cellularModemTemperature", "oid": "1.3.6.1.4.1.41916.16.1.4.1.12"}},
  {"module": "CISCO-FIREPOWER-AP-COMPUTE-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.2.1.12", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-AP-COMPUTE-MIB.my", "errors": 1}], "symbol": {"name": "cfprApComputeIOHubEnvStatsHistTemperature", "oid": "1.3.6.1.4.1.9.9.826.2.1.12.20.1.7", "more": 7}},
  {"module": "CISCO-FIREPOWER-AP-EQUIPMENT-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.2.1.20", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-AP-EQUIPMENT-MIB.my", "errors": 0}], "symbol": {"name": "cfprApEquipmentPhysicalDefMaximumTemperature", "oid": "1.3.6.1.4.1.9.9.826.2.1.20.101.1.9", "more": 2}},
  {"module": "CISCO-FIREPOWER-AP-MEMORY-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.2.1.50", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-AP-MEMORY-MIB.my", "errors": 0}], "symbol": {"name": "cfprApMemoryBufferUnitEnvStatsHistTemperature", "oid": "1.3.6.1.4.1.9.9.826.2.1.50.6.1.7", "more": 15}},
  {"module": "CISCO-FIREPOWER-AP-PROCESSOR-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.2.1.66", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-AP-PROCESSOR-MIB.my", "errors": 0}], "symbol": {"name": "cfprApProcessorEnvStatsHistTemperature", "oid": "1.3.6.1.4.1.9.9.826.2.1.66.3.1.11", "more": 7}},
  {"module": "CISCO-FIREPOWER-AP-STORAGE-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.2.1.74", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-AP-STORAGE-MIB.my", "errors": 1}], "symbol": {"name": "cfprApStorageRaidBatteryTemperature", "oid": "1.3.6.1.4.1.9.9.826.2.1.74.32.1.24"}},
  {"module": "CISCO-FIREPOWER-COMPUTE-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.1.12", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-COMPUTE-MIB.my", "errors": 0}], "symbol": {"name": "cfprComputeIOHubEnvStatsHistTemperature", "oid": "1.3.6.1.4.1.9.9.826.1.12.20.1.7", "more": 7}},
  {"module": "CISCO-FIREPOWER-EQUIPMENT-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.1.20", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-EQUIPMENT-MIB.my", "errors": 0}], "symbol": {"name": "cfprEquipmentPhysicalDefMaximumTemperature", "oid": "1.3.6.1.4.1.9.9.826.1.20.99.1.9", "more": 2}},
  {"module": "CISCO-FIREPOWER-MEMORY-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.1.50", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-MEMORY-MIB.my", "errors": 0}], "symbol": {"name": "cfprMemoryBufferUnitEnvStatsHistTemperature", "oid": "1.3.6.1.4.1.9.9.826.1.50.6.1.7", "more": 15}},
  {"module": "CISCO-FIREPOWER-PROCESSOR-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.1.66", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-PROCESSOR-MIB.my", "errors": 0}], "symbol": {"name": "cfprProcessorEnvStatsHistTemperature", "oid": "1.3.6.1.4.1.9.9.826.1.66.3.1.11", "more": 7}},
  {"module": "CISCO-FIREPOWER-STORAGE-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.826.1.74", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-FIREPOWER-STORAGE-MIB.my", "errors": 0}], "symbol": {"name": "cfprStorageRaidBatteryTemperature", "oid": "1.3.6.1.4.1.9.9.826.1.74.35.1.24"}},
  {"module": "CISCO-CGW-CELL-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.1059", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-CGW-CELL-MIB.my", "errors": 3}], "symbol": {"name": "ciscoCgwCellModemTemperature", "oid": "1.3.6.1.4.1.9.9.1059.1.1.1.9"}},
  {"module": "CISCO-ENVMON-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.13", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-ENVMON-MIB.my", "errors": 0}, {"source": "netdisco", "sourceName": "netdisco-mibs", "path": "cisco/CISCO-ENVMON-MIB.my", "errors": 0}, {"source": "librenms", "sourceName": "LibreNMS", "path": "mibs/cisco/CISCO-ENVMON-MIB", "errors": 0}, {"source": "pysnmp", "sourceName": "pysnmp's MIB corpus", "path": "asn1/CISCO-ENVMON-MIB", "errors": 0}], "symbol": {"name": "ciscoEnvMonEnableTemperatureNotification", "oid": "1.3.6.1.4.1.9.9.13.2.3", "more": 10}},
  {"module": "CISCO-ES-STACK-MIB", "state": "index", "root": "1.3.6.1.4.1.9", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v1/VIPER-MIB.my", "errors": 2}, {"source": "netdisco", "sourceName": "netdisco-mibs", "path": "cisco/VIPER-MIB.my", "errors": 2}, {"source": "pysnmp", "sourceName": "pysnmp's MIB corpus", "path": "asn1/CISCO-ES-STACK-MIB", "errors": 2}], "symbol": {"name": "ciscoEsStackSwitchTemperature", "oid": "1.3.6.1.4.1.9.5.14.2.1.1.8"}},
  {"module": "CISCO-LWAPP-MESH-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.616", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-LWAPP-MESH-MIB.my", "errors": 0}, {"source": "netdisco", "sourceName": "netdisco-mibs", "path": "cisco/CISCO-LWAPP-MESH-MIB.my", "errors": 0}, {"source": "pysnmp", "sourceName": "pysnmp's MIB corpus", "path": "asn1/CISCO-LWAPP-MESH-MIB", "errors": 0}], "symbol": {"name": "ciscoLwappMeshTemperatureStateChange", "oid": "1.3.6.1.4.1.9.9.616.0.14", "more": 2}},
  {"module": "CISCO-OPTICAL-OTS-MIB", "state": "index", "root": "1.3.6.1.4.1.9.9.834", "vendor": "ciscoSystems", "importedBy": 0, "copies": [{"source": "cisco", "sourceName": "Cisco", "path": "v2/CISCO-OPTICAL-OTS-MIB.my", "errors": 0}], "symbol": {"name": "CiscoOpticalOtsTemperature", "more": 2}},
];
export const SYMBOLS_PAGE = {
  rows: SYMBOL_ROWS,
  total: 40,
  counts: {"index": 40},
  indexBuilt: '2026-12-09T01:16:20Z',
  asked: 4,
  symbols: 'searched',
  symbolsLacking: ["netdisco", "librenms", "pysnmp"],
};
export const SYMBOLS_MODULE_INFO = {
  byFirstArgument: { 'AIRESPACE-WIRELESS-MIB': {
    "row": {
      "module": "AIRESPACE-WIRELESS-MIB",
      "state": "index",
      "root": "1.3.6.1.4.1.14179.2",
      "vendor": "Airespace, Inc (formerly 'Black Storm Networks')",
      "importedBy": 0,
      "copies": [
        {
          "source": "cisco",
          "sourceName": "Cisco",
          "path": "v2/AIRESPACE-WIRELESS-MIB.my",
          "errors": 6
        },
        {
          "source": "netdisco",
          "sourceName": "netdisco-mibs",
          "path": "cisco/AIRESPACE-WIRELESS-MIB.my",
          "errors": 6
        },
        {
          "source": "librenms",
          "sourceName": "LibreNMS",
          "path": "mibs/cisco/AIRESPACE-WIRELESS-MIB",
          "errors": 6
        },
        {
          "source": "pysnmp",
          "sourceName": "pysnmp's MIB corpus",
          "path": "asn1/AIRESPACE-WIRELESS-MIB",
          "errors": 6
        }
      ]
    },
    "imports": [
      "AIRESPACE-REF-MIB",
      "SNMPv2-CONF",
      "SNMPv2-SMI",
      "SNMPv2-TC"
    ],
    "importedBy": [],
    "subtrees": [
      "1.3.6.1.4.1.14179.2"
    ]
  } },
  otherwise: LIBRARY_MODULE,
};

/** Every module the sources hold, the library's own index rows included once. */
const SOURCE_MODULES = new Map([...LIBRARY_ROWS, ...SOURCES_ROWS]
  .filter((row) => row.state === 'index').map((row) => [row.module, row]));

/**
 * What the modules define, for a search by an object's name: the loaded
 * modules' own definitions, and Cisco's symbols, which the demo's settings say
 * were downloaded (MibSymbolsSources). The OIDs are the published symbols'.
 */
const DEFINITIONS = [
  ['CISCO-PROCESS-MIB', 'cpmCPUTotal5secRev', '1.3.6.1.4.1.9.9.109.1.1.1.1.6', true],
  ['CISCO-PROCESS-MIB', 'cpmCPUTotal1minRev', '1.3.6.1.4.1.9.9.109.1.1.1.1.7', true],
  ['CISCO-PROCESS-MIB', 'cpmCPUTotal5minRev', '1.3.6.1.4.1.9.9.109.1.1.1.1.8', true],
  ['IF-MIB', 'ifInOctets', '1.3.6.1.2.1.2.2.1.10', true],
  ['IF-MIB', 'ifOutOctets', '1.3.6.1.2.1.2.2.1.16', true],
  ['IF-MIB', 'ifName', '1.3.6.1.2.1.31.1.1.1.1', true],
  ['IF-MIB', 'ifHCInOctets', '1.3.6.1.2.1.31.1.1.1.6', true],
  ['HOST-RESOURCES-MIB', 'hrProcessorLoad', '1.3.6.1.2.1.25.3.3.1.2', true],
  ['SNMPv2-MIB', 'sysDescr', '1.3.6.1.2.1.1.1', true],
  ['SNMPv2-MIB', 'sysUpTime', '1.3.6.1.2.1.1.3', true],
  ['SNMPv2-MIB', 'sysName', '1.3.6.1.2.1.1.5', true],
  ['CISCO-ENTITY-SENSOR-MIB', 'entSensorType', '1.3.6.1.4.1.9.9.91.1.1.1.1.1', false],
  ['CISCO-ENTITY-SENSOR-MIB', 'entSensorValue', '1.3.6.1.4.1.9.9.91.1.1.1.1.4', false],
  ['CISCO-ENTITY-SENSOR-MIB', 'entSensorThresholdValue', '1.3.6.1.4.1.9.9.91.1.2.1.1.4', false],
  ['CISCO-ENTITY-FRU-CONTROL-MIB', 'cefcFRUPowerOperStatus', '1.3.6.1.4.1.9.9.117.1.1.2.1.2', false],
  ['CISCO-ENTITY-ALARM-MIB', 'ceAlarmDescrText', '1.3.6.1.4.1.9.9.138.1.1.2.1.3', false],
].map(([module, name, oid, loaded]) => ({ module, name, oid, loaded }));

/** The sources the demo has not downloaded the definitions of. */
const LACKING = ['netdisco', 'librenms', 'pysnmp'];

/**
 * The modules whose definitions match, after those the query names, as Go
 * ranks them (librarySymbols): the name whole, then its beginning, then a
 * part, each by the name, a module once with how many others match.
 */
function bySymbol(lower, index, pool, named) {
  const rank = (name) => (name === lower ? 0 : name.startsWith(lower) ? 1 : 2);
  const found = DEFINITIONS
    .filter((d) => (d.loaded || index) && d.name.toLowerCase().includes(lower))
    .sort((a, b) => rank(a.name.toLowerCase()) - rank(b.name.toLowerCase())
      || a.name.toLowerCase().localeCompare(b.name.toLowerCase()));
  const byModule = new Map();
  for (const d of found) {
    if (named.has(d.module)) continue;
    const seen = byModule.get(d.module);
    if (seen) seen.more++;
    else byModule.set(d.module, { name: d.name, oid: d.oid, loaded: d.loaded, more: 0 });
  }
  return [...byModule].flatMap(([module, symbol]) => {
    const row = pool.find((r) => r.module === module);
    return row ? [{ ...row, symbol }] : [];
  });
}

const isOID = (text) => /^\.?\d+(\.\d+)+$/.test(text);
const onPath = (oid, root) => !!root && (oid === root || oid.startsWith(`${root}.`) || root.startsWith(`${oid}.`));

/**
 * MibLibrarySearch, as Go answers it: a dotted query is an OID and lists the
 * modules on its path, anything else is part of a name, the exact name first;
 * a vendor and a state narrow it, the counts are per state before the state
 * is applied, and the sources' modules join the library's when asked.
 */
export function searchLibrary(query = {}) {
  const text = String(query.text || '').trim().replace(/^\./, '');
  const vendor = String(query.vendor || '').trim().toLowerCase();
  const source = String(query.source || '').trim();
  const library = new Set(LIBRARY_ROWS.map((row) => row.module));
  let pool = [...LIBRARY_ROWS];
  if (query.index) {
    pool = pool.concat([...SOURCE_MODULES.values()].filter((row) => !library.has(row.module)));
    if (source) pool = pool.filter((row) => row.state !== 'index' || row.copies.some((c) => c.source === source));
  }
  const oid = isOID(text) ? text : '';
  const lower = text.toLowerCase();
  const symbols = !oid && lower.length >= 3;
  const named = pool
    .filter((row) => (oid ? onPath(oid, row.root) : row.module.toLowerCase().includes(lower)))
    .sort((a, b) => (b.module.toLowerCase() === lower) - (a.module.toLowerCase() === lower) || a.module.localeCompare(b.module));
  const matched = named
    .concat(symbols ? bySymbol(lower, !!query.index, pool, new Set(named.map((row) => row.module))) : [])
    .filter((row) => !vendor || String(row.vendor || '').toLowerCase().includes(vendor));
  const counts = {};
  for (const row of matched) counts[row.state] = (counts[row.state] || 0) + 1;
  const shown = query.state ? matched.filter((row) => row.state === query.state) : matched;
  const offset = Number(query.offset) || 0;
  const limit = Number(query.limit) || shown.length;
  return {
    rows: shown.slice(offset, offset + limit),
    total: shown.length,
    counts,
    oid,
    indexBuilt: query.index ? '2026-12-09T01:16:20Z' : '',
    asked: query.index ? 4 : 0,
    symbols: symbols ? 'searched' : '',
    symbolsLacking: symbols && query.index ? LACKING : undefined,
  };
}

/** MibModuleInfo for any module the Library lists, as Go describes it. */
export function moduleInfo(module) {
  if (module === LIBRARY_MODULE.row.module) return LIBRARY_MODULE;
  const fromSources = SOURCES_MODULE_INFO.byFirstArgument[module];
  if (fromSources) return fromSources;
  const row = LIBRARY_ROWS.find((r) => r.module === module) || SOURCE_MODULES.get(module);
  if (!row) return null;
  const node = LIBRARY_GRAPH.find((n) => n.module === module);
  return {
    row,
    imports: node ? node.imports : [],
    importedBy: node ? node.importedBy : [],
    subtrees: row.root ? [row.root] : [],
  };
}
