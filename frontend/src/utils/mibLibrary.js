// The MIB Library in the renderer (design/mib-library.md): what a module's
// state reads as, which modules an action applies to, and which folder of the
// settings a module's file is switched on or off in.
//
// Go decides every state (internal/app/miblibrary.go), from the verdicts and
// the dependency graph; nothing here judges a module, so the Library cannot
// disagree with the editor's file list or the import report.

import { megabytes } from './mibSources.js';

export const LOADED = 'loaded';
export const ERROR = 'error';
export const FAILED = 'failed';
export const OFF = 'off';
export const BUILT_IN = 'builtin';
export const INDEX = 'index';
export const MISSING = 'missing';

/** Every state, in the order the filter offers them. */
export const STATES = [LOADED, ERROR, FAILED, OFF, BUILT_IN, INDEX, MISSING];

/** An icon per state, from icons.js. */
export const STATE_ICONS = {
  [LOADED]: 'circle-check',
  [ERROR]: 'circle-alert',
  [FAILED]: 'circle-x',
  [OFF]: 'eye-off',
  [BUILT_IN]: 'package',
  [INDEX]: 'download',
  [MISSING]: 'triangle-alert',
};

/** The states whose file is in the last load. */
const IN_LOAD = [LOADED, ERROR, FAILED];

/**
 * The state of the Library a verdict's files are in: a file that loads with
 * warnings is loaded, its warnings are the editor's to show.
 */
export function stateOfVerdict(level) {
  return { failed: FAILED, error: ERROR, warning: LOADED, ok: LOADED }[level] || '';
}

/** A page of the Library holds this many modules. */
export const PAGE = 100;

/**
 * The search Go is asked for (MibLibraryQuery): the library's modules, with
 * the modules they import and no file declares; with `index`, every module
 * the sources asked hold as well, and `source` keeps one source's.
 */
export function libraryQuery({ text = '', state = '', vendor = '', source = '', index = false } = {}, offset = 0, limit = PAGE) {
  return {
    text: String(text).trim(),
    state: STATES.includes(state) ? state : '',
    source: String(source || '').trim(),
    vendor: String(vendor).trim(),
    index: !!index,
    offset: Math.max(0, offset | 0),
    limit,
  };
}

/** Every module a page's counts add up to: what "all" offers. */
export function totalOf(counts) {
  return Object.values(counts || {}).reduce((n, c) => n + (c | 0), 0);
}

/**
 * The rows shown after a page arrives: the page alone when it is the first,
 * else appended to what is shown, a module never twice (the library can
 * change between two pages).
 */
export function mergePage(shown, page, offset) {
  const rows = (page && Array.isArray(page.rows)) ? page.rows : [];
  if (!offset) return rows;
  const seen = new Set((shown || []).map((r) => r.module));
  return [...(shown || []), ...rows.filter((r) => !seen.has(r.module))];
}

/**
 * A folder as written, for comparing: Go gives the folder a file was read
 * from, the settings keep the folder as typed or picked, and the two may
 * differ by a separator.
 */
export function normaliseFolder(path) {
  const s = String(path || '').replace(/\\/g, '/').replace(/\/{2,}/g, '/');
  return s.length > 1 ? s.replace(/\/$/, '') : s;
}

/**
 * The folder of the settings a row's file is switched in: the MIB folder or
 * an added one, as mibPathsStore keys them; '' when it is neither. Exact
 * first, then whatever the case, for Windows, whose paths ignore it.
 */
export function folderKeyOf(folder, mibFolder, addedFolders) {
  if (!folder) return '';
  const want = normaliseFolder(folder);
  const all = [mibFolder, ...(addedFolders || [])].filter(Boolean);
  const exact = all.find((f) => normaliseFolder(f) === want);
  if (exact) return exact;
  const lower = want.toLowerCase();
  return all.find((f) => normaliseFolder(f).toLowerCase() === lower) || '';
}

/** Whether a row's file is switched on, as mibPathsStore says. */
export function switchedOn(row, key, enabledMibs) {
  return !!row?.file && enabledMibs?.[key]?.[row.file] !== false;
}

/** Whether the module is in the MIB tree, so that it can be shown there. */
export function inTree(row) {
  return !!row && [LOADED, ERROR, BUILT_IN].includes(row.state);
}

/**
 * What can be done to a selection, each with the modules it applies to: a
 * module is switched on when it is off, and off when its file is in the
 * load; anything with a file can be exported or opened in the editor; a
 * module only a source holds is fetched, from its preferred copy.
 */
export function actionsFor(rows) {
  const list = (rows || []).filter(Boolean);
  const withFile = list.filter((r) => r.file);
  return {
    switchOn: withFile.filter((r) => r.state === OFF),
    switchOff: withFile.filter((r) => IN_LOAD.includes(r.state)),
    exportable: withFile,
    editor: withFile.length === 1 ? withFile[0] : null,
    fetch: list.filter(fetchable),
  };
}

/** Whether a module can be fetched: only a source holds it. */
export function fetchable(row) {
  return !!row && row.state === INDEX && Array.isArray(row.copies) && row.copies.length > 0;
}

/**
 * What fetching several modules did, from one outcome per module asked —
 * { module, result } with MibIndexFetch's answer, or { module, error }.
 * A fetch that met a problem imported nothing; an import every fetched
 * module still lacks is said once, unless another fetch brought it.
 */
export function fetchSummary(outcomes) {
  const list = (outcomes || []).filter((o) => o && o.module);
  const done = list.filter((o) => o.result && !o.result.problem && !o.error);
  const brought = new Set(done.flatMap((o) => (o.result.fetched || []).map((f) => f.module)));
  const missing = [...new Set(done.flatMap((o) => o.result.missing || []))].filter((m) => !brought.has(m)).sort();
  return {
    done: done.map((o) => o.module),
    files: done.reduce((n, o) => n + (o.result.fetched || []).length, 0),
    brought: [...brought],
    problems: list.filter((o) => !o.error && o.result?.problem).map((o) => ({ ...o.result.problem, module: o.module })),
    errors: list.filter((o) => o.error).map((o) => ({ module: o.module, error: String(o.error) })),
    missing,
    imported: done.flatMap((o) => o.result.imported || []),
  };
}

/**
 * The modules of a selection something else imports: switched off, what
 * those import from them resolves to nothing.
 */
export function importedAmong(rows) {
  return (rows || []).filter((r) => (r.importedBy | 0) > 0).map((r) => r.module);
}

/** A selection with one module added or taken out. */
export function toggled(selected, module) {
  const list = selected || [];
  return list.includes(module) ? list.filter((m) => m !== module) : [...list, module];
}

/** The rows of the selection that are on screen, in the order shown. */
export function selectedRows(rows, selected) {
  const set = new Set(selected || []);
  return (rows || []).filter((r) => set.has(r.module));
}

/**
 * A LAST-UPDATED or REVISION as a date and a time, UTC: "202312011200Z" or,
 * before 2000, "9912011200Z". What does not read as one is shown as written.
 */
export function smiDate(value) {
  const s = String(value || '').trim();
  const m = /^(\d{2}|\d{4})(\d{2})(\d{2})(\d{2})(\d{2})Z$/i.exec(s);
  if (!m) return s;
  const year = m[1].length === 2 ? '19' + m[1] : m[1];
  const [month, day, hour, minute] = [m[2], m[3], m[4], m[5]].map(Number);
  if (month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59) return s;
  return `${year}-${m[2]}-${m[3]} ${m[4]}:${m[5]}`;
}

/**
 * The file to name beside a module in the list: none when it is the module's
 * name with an extension a MIB is commonly given, which says nothing more,
 * whatever the folder it is in.
 */
export function shownFile(row) {
  const file = row?.file || '';
  if (!file) return '';
  const base = file.replace(/^.*\//, '').replace(/\.(my|mib|txt|mi2|smi)$/i, '');
  return base.toLowerCase() === String(row.module || '').toLowerCase() ? '' : file;
}

/** The folder a row's file is in, which its name says below the settings' one. */
export function fileFolder(row) {
  const folder = row?.folder || '';
  const cut = (row?.file || '').lastIndexOf('/');
  return folder && cut >= 0 ? `${folder}/${row.file.slice(0, cut)}` : folder;
}

/**
 * Whether a text is long enough to be folded: more lines, or more characters,
 * than a folded paragraph shows.
 */
export function isLong(text, lines = 6, chars = 480) {
  const s = String(text || '');
  return s.length > chars || s.split('\n').length > lines;
}

/** The entry of the dependency roll (utils/mibDependencies.js) for a module. */
export function missingEntry(roll, module) {
  return (roll?.missing || []).find((m) => m.module === module) || null;
}

/**
 * The sources a search lacked the object names of (MibLibraryPage's
 * symbolsLacking, in the order asked), each with its name from the index's
 * sources and the size of its download in megabytes when the release says it
 * (MibSymbolsOffers): 0 when it does not.
 */
export function lackingOffers(lacking, sources, offers) {
  const names = new Map((Array.isArray(sources) ? sources : []).map((s) => [s.id, s.name]));
  return (Array.isArray(lacking) ? lacking : []).map((id) => ({
    id,
    name: names.get(id) || id,
    mb: megabytes(offers?.[id]),
  }));
}
