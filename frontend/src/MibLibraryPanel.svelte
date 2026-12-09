<script>
  import { onMount, onDestroy } from 'svelte';
  import { _ } from 'svelte-i18n';
  import { get } from 'svelte/store';
  import Icon from './Icon.svelte';
  import ModuleDetail from './miblibrary/ModuleDetail.svelte';
  import FetchResult from './miblibrary/FetchResult.svelte';
  import { mibStore, mibDiagnostics } from './stores/mibStore';
  import { mibPathsStore } from './stores/mibPathsStore';
  import { mibStatusStore } from './stores/mibStatusStore';
  import { mibSources } from './stores/mibSources';
  import { mibEditorStore } from './stores/mibEditorStore';
  import { notificationStore } from './stores/notifications';
  import { requestTreeNode } from './stores/treeRequest';
  import { requestSettings } from './stores/settingsRequest';
  import { showMibView, libraryRequest, claimLibraryRequest, librarySearchesSources } from './stores/mibView';
  import { dependencyRoll } from './utils/mibDependencies';
  import { orderedSources } from './utils/mibSources';
  import { EventsOn } from '../wailsjs/runtime/runtime';
  import { buildImportReport, reportNeedsAttention, IMPORTED, REPLACED } from './utils/importReport';
  import {
    STATES, STATE_ICONS, PAGE, libraryQuery, totalOf, mergePage, folderKeyOf, actionsFor,
    importedAmong, toggled, selectedRows, shownFile, fetchSummary, lackingOffers,
  } from './utils/mibLibrary';
  import {
    MibLibrarySearch, GetPersistentMibDirectory, ListMibFiles, ListMibOrigins,
    MibEditorExportWithDependencies, MibIndexFetch, MibIndexSources, MibFileStatuses,
    MibSymbolsOffers, MibSymbolsFetch,
  } from '../wailsjs/go/app/App';

  // The MIB Library (design/mib-library.md): the modules of the library, each
  // in the state Go gives it (internal/app/miblibrary.go), and what can be
  // done to them; with the sources, every module of the index besides, to be
  // fetched. The list is searched in Go, one page at a time.

  let text = '';
  let vendor = '';
  let state = '';
  /** One source's modules only, by its ID; "" for every source asked. */
  let source = '';

  let rows = [];
  let total = 0;
  let counts = {};
  let oid = '';
  let asked = 0;
  let indexBuilt = '';
  let searching = false;
  let failure = '';
  /**
   * Whether the query was looked for among the modules' definitions too
   * ('searched', or 'reading' while the sources' are read: the page is asked
   * again on mib:symbols), and the sources asked whose definitions are not
   * downloaded.
   */
  let symbols = '';
  let lacking = [];
  /** The size of each source's download, asked once when it is offered. */
  let offers = null;
  /** The source whose definitions are being downloaded. */
  let downloading = '';

  /** The index's sources, as Settings → MIB lists them. */
  let sources = [];
  /** The module being fetched, while a fetch runs. */
  let fetching = '';
  /** What the last fetch did, when it has something to read. */
  let fetchResult = null;

  /** The module the detail shows. */
  let current = '';
  /** The modules ticked, for the actions on several at once. */
  let selected = [];
  /** Raised after every load, so the detail asks again. */
  let generation = 0;

  let mibFolder = '';
  /** Where each file of the MIB folder came from, by file name. */
  let origins = {};

  let token = 0;
  let timer = null;

  async function search(offset = 0, limit = PAGE) {
    const mine = ++token;
    searching = true;
    try {
      const index = get(librarySearchesSources);
      const query = libraryQuery({ text, state, vendor, index, source: index ? source : '' }, offset, limit);
      const page = await MibLibrarySearch(query, get(mibSources));
      if (mine !== token) return;
      rows = mergePage(rows, page, offset);
      total = page?.total || 0;
      counts = page?.counts || {};
      oid = page?.oid || '';
      asked = page?.asked || 0;
      indexBuilt = page?.indexBuilt || '';
      symbols = page?.symbols || '';
      lacking = page?.symbolsLacking || [];
      failure = '';
    } catch (e) {
      if (mine !== token) return;
      failure = String(e?.message || e);
      if (!offset) rows = [];
    } finally {
      if (mine === token) searching = false;
    }
  }

  // One trigger for every search, so that their order cannot matter: what
  // the person types is searched once they pause; a load (mibStatusStore
  // answers again after every one, and after every change of the muted rules)
  // or other sources asked search at once, for as many rows as are shown, so
  // that the list does not jump back to its first page; a change of scope
  // searches at once from the top.
  let last = null;
  function schedule(statuses, prefs, scope) {
    clearTimeout(timer);
    const changed = !last || last.statuses !== statuses || last.prefs !== prefs;
    const loaded = !last || last.statuses !== statuses;
    const rescoped = !last || last.scope !== scope;
    last = { statuses, prefs, scope };
    if (rescoped && !changed) {
      search(0);
      return;
    }
    if (!changed) {
      timer = setTimeout(() => search(0), 200);
      return;
    }
    search(0, Math.min(500, Math.max(PAGE, rows.length)));
    generation++;
    if (loaded) loadOrigins();
  }
  $: schedule($mibStatusStore, $mibSources, `${$librarySearchesSources}/${source}`, text, vendor, state);
  $: if (!$librarySearchesSources) source = '';
  $: shownSources = orderedSources(sources, $mibSources).filter((s) => s.on);
  $: if (source && sources.length && !shownSources.some((s) => s.id === source)) source = '';

  // Asked from elsewhere: the settings' "open the Library", later the finder.
  $: claimed = claimLibraryRequest($libraryRequest);
  $: if (claimed) {
    text = claimed.text || '';
    state = STATES.includes(claimed.state) ? claimed.state : '';
    vendor = '';
    if (claimed.module) current = claimed.module;
  }

  async function loadOrigins() {
    try {
      const list = (await ListMibOrigins()) || [];
      origins = Object.fromEntries(list.map((o) => [o.file, o]));
    } catch (e) {
      origins = {};
    }
  }

  // The sources' definitions are read in the background on the first search
  // that needs them; the search that answered meanwhile is asked again.
  let stopListening = null;
  onMount(() => {
    stopListening = EventsOn('mib:symbols', () => {
      if (symbols === 'reading') search(0, Math.min(500, Math.max(PAGE, rows.length)));
    });
  });

  $: offered = !rows.length && !searching && !failure && symbols === 'searched' ? lacking : [];
  $: if (offered.length && offers === null) loadOffers();
  $: lackingShown = lackingOffers(offered, sources, offers);

  async function loadOffers() {
    offers = {};
    try {
      offers = (await MibSymbolsOffers()) || {};
    } catch (e) {
      /* the downloads are offered without their size */
    }
  }

  async function downloadSymbols(source) {
    if (downloading) return;
    downloading = source.id;
    try {
      const state = await MibSymbolsFetch(source.id);
      if (state?.state === 'kept') {
        notificationStore.add(t('mibLibrary.symbols.taken', { name: source.name, count: state.symbols || 0 }), 'success');
      } else {
        notificationStore.add(t('mibLibrary.symbols.unpublished', { name: source.name }), 'warning');
      }
    } catch (e) {
      notificationStore.add(t('mibLibrary.symbols.failed', { name: source.name, error: String(e?.message || e) }), 'error');
    } finally {
      downloading = '';
    }
    search(0);
  }

  onMount(async () => {
    try {
      mibFolder = (await GetPersistentMibDirectory()) || '';
    } catch (e) {
      mibFolder = '';
    }
    try {
      sources = (await MibIndexSources())?.sources || [];
    } catch (e) {
      sources = [];
    }
  });

  onDestroy(() => {
    clearTimeout(timer);
    if (typeof stopListening === 'function') stopListening();
  });

  $: roll = dependencyRoll($mibDiagnostics);
  $: chosen = selectedRows(rows, selected);
  $: actions = actionsFor(chosen);
  $: allShownSelected = rows.length > 0 && chosen.length === rows.length;
  $: currentRow = rows.find((r) => r.module === current) || null;

  function toggleAllShown(all) {
    selected = all ? [] : rows.map((r) => r.module);
  }

  const t = (key, values) => get(_)(key, values ? { values } : undefined);

  // Switching a file on or off is the settings' flag (mibPathsStore), then a
  // load: the state shown is the load's, so it is loaded at once. A file of
  // an added folder the store has not listed yet is listed first, since the
  // load asks only for what the store lists there.
  async function setSwitched(list, on) {
    const paths = get(mibPathsStore);
    if (!on) {
      const imported = importedAmong(list);
      if (imported.length && !window.confirm(t('mibLibrary.switchOffConfirm', {
        count: imported.length, modules: imported.join(', '),
      }))) return;
    }
    const added = new Set();
    for (const row of list) {
      const key = folderKeyOf(row.folder, mibFolder, paths.customPaths);
      if (!key) {
        notificationStore.add(t('mibLibrary.notSwitchable', { file: row.file }), 'warning');
        continue;
      }
      if (key !== mibFolder) added.add(key);
      mibPathsStore.setMibEnabled(key, row.file, on);
    }
    for (const key of added) {
      try {
        mibPathsStore.setDetectedMibs(key, (await ListMibFiles(key)) || []);
      } catch (e) {
        /* the load reads what the store already lists */
      }
    }
    selected = [];
    await mibStore.load();
  }

  async function openInEditor(row) {
    if (!row?.file) return;
    if (mibEditorStore.dirty() && !window.confirm(t('mibEditor.discardConfirm'))) return;
    try {
      await mibEditorStore.open(row.file);
    } catch (e) {
      notificationStore.add(String(e?.message || e), 'error');
      return;
    }
    showMibView('editor');
  }

  function showInTree(row) {
    if (!row?.root) {
      notificationStore.add(t('mibEditor.fileActions.notInTree', { module: row?.module || '' }), 'warning');
      return;
    }
    requestTreeNode(row.root, row.module);
  }

  async function exportWithDeps(list) {
    const files = list.map((r) => r.file).filter(Boolean);
    if (!files.length) return;
    try {
      const r = await MibEditorExportWithDependencies(files);
      if (!r || !r.path) return; // cancelled
      notificationStore.add(t('mibEditor.fileActions.exported', { count: (r.files || []).length, path: r.path }), 'success');
      if ((r.missing || []).length) {
        notificationStore.add(t('mibEditor.fileActions.exportMissing', { modules: r.missing.join(', ') }), 'warning');
      }
    } catch (e) {
      notificationStore.add(String(e?.message || e), 'error');
    }
  }

  // Fetching is the finder's (MibIndexFetch: the module with what it imports
  // the library lacks, each file checked against the index, imported as a
  // drop is), one module after another; a module an earlier fetch brought
  // as an import is not fetched again. Then the MIBs are loaded, which is
  // what moves the rows to their new state.
  async function fetchModules(list) {
    if (fetching || !list.length) return;
    const outcomes = [];
    const brought = new Set();
    try {
      for (const row of list) {
        const copy = (row.copies || [])[0];
        if (!copy || brought.has(row.module)) continue;
        fetching = row.module;
        try {
          const result = await MibIndexFetch(copy.source, row.module, get(mibSources));
          outcomes.push({ module: row.module, result });
          for (const f of result?.fetched || []) brought.add(f.module);
        } catch (e) {
          outcomes.push({ module: row.module, error: e?.message || e });
        }
      }
    } finally {
      fetching = '';
    }
    const summary = fetchSummary(outcomes);
    if (summary.imported.some((r) => r.outcome === IMPORTED || r.outcome === REPLACED)) {
      try {
        mibPathsStore.setDetectedMibs(mibFolder, (await ListMibFiles(mibFolder)) || []);
      } catch (e) {
        /* the load reads what the store already lists */
      }
      await mibStore.loadSilent();
    }
    let statuses = [];
    try {
      statuses = (await MibFileStatuses()) || [];
    } catch (e) {
      statuses = [];
    }
    const report = buildImportReport(summary.imported, get(mibDiagnostics), statuses);
    selected = [];
    if (summary.done.length) {
      notificationStore.add(t('mibLibrary.fetch.done', { count: summary.done.length, files: summary.files }), 'success');
    }
    const attention = reportNeedsAttention(report);
    if (attention || summary.problems.length || summary.errors.length || summary.missing.length) {
      fetchResult = { summary, report: attention ? report : null };
    }
  }

  function pick(module) {
    current = module;
  }
</script>

<div class="library">
  <div class="toolbar">
    <div class="search">
      <Icon name="search" size={14} />
      <input type="search" bind:value={text} placeholder={$_('mibLibrary.searchPlaceholder')}
        aria-label={$_('mibLibrary.searchPlaceholder')} spellcheck="false" />
    </div>
    <input class="vendor" type="search" bind:value={vendor} placeholder={$_('mibLibrary.vendorPlaceholder')}
      aria-label={$_('mibLibrary.vendorPlaceholder')} spellcheck="false" />
    <div class="scope" role="group" aria-label={$_('mibLibrary.scope.label')}>
      <button class:active={!$librarySearchesSources} aria-pressed={!$librarySearchesSources}
        on:click={() => librarySearchesSources.set(false)}>
        {$_('mibLibrary.scope.library')}
      </button>
      <button class:active={$librarySearchesSources} aria-pressed={$librarySearchesSources}
        on:click={() => librarySearchesSources.set(true)}>
        <Icon name="package" size={13} /> {$_('mibLibrary.scope.sources')}
      </button>
    </div>
    {#if $librarySearchesSources && shownSources.length > 1}
      <select class="source" bind:value={source} aria-label={$_('mibLibrary.scope.source')}>
        <option value="">{$_('mibLibrary.scope.everySource')}</option>
        {#each shownSources as s (s.id)}
          <option value={s.id}>{s.name}</option>
        {/each}
      </select>
    {/if}
    {#if searching || $mibStore.isLoading || fetching}
      <Icon name="loader-circle" size={14} class="icon-spin" />
    {/if}
  </div>

  <div class="states" role="group" aria-label={$_('mibLibrary.stateFilter')}>
    <button class="chip" class:active={state === ''} aria-pressed={state === ''} on:click={() => (state = '')}>
      {$_('mibLibrary.allStates')} <span class="n">{totalOf(counts)}</span>
    </button>
    {#each STATES as s (s)}
      {#if counts[s] > 0 || state === s}
        <button class="chip state-{s}" class:active={state === s} aria-pressed={state === s} on:click={() => (state = s)}>
          <Icon name={STATE_ICONS[s]} size={13} /> {$_('mibLibrary.state.' + s)} <span class="n">{counts[s] || 0}</span>
        </button>
      {/if}
    {/each}
  </div>

  {#if oid}
    <p class="hint">{$_('mibLibrary.oidQuery', { values: { oid } })}</p>
  {/if}
  {#if $librarySearchesSources && !searching && !failure}
    {#if asked === 0}
      <p class="hint warn">
        {$_('mibLibrary.scope.noneAsked')}
        <button class="link" on:click={() => requestSettings('mibs')}>{$_('mibFinder.openSettings')}</button>
      </p>
    {:else}
      <p class="hint">{$_('mibLibrary.scope.asked', { values: { count: asked, date: indexBuilt.slice(0, 10) } })}</p>
    {/if}
  {/if}
  {#if fetching}
    <p class="hint">{$_('mibLibrary.fetch.running', { values: { module: fetching } })}</p>
  {/if}
  {#if symbols === 'reading'}
    <p class="hint"><Icon name="loader-circle" size={12} class="icon-spin" /> {$_('mibLibrary.symbols.reading')}</p>
  {/if}

  <div class="body">
    <div class="list-pane">
      <div class="list-head">
        <label class="select-all">
          <input type="checkbox" checked={allShownSelected} disabled={!rows.length}
            on:change={() => toggleAllShown(allShownSelected)} />
          {$_('mibLibrary.selectAll')}
        </label>
        <span class="count">{$_('mibLibrary.count', { values: { shown: rows.length, total } })}</span>
      </div>

      {#if chosen.length}
        <div class="selection">
          <span>{$_('mibLibrary.selected', { values: { count: chosen.length } })}</span>
          {#if actions.fetch.length}
            <button class="btn btn-small" disabled={!!fetching || $mibStore.isLoading} on:click={() => fetchModules(actions.fetch)}>
              <Icon name="download" size={13} /> {$_('mibLibrary.fetch.action')} ({actions.fetch.length})
            </button>
          {/if}
          {#if actions.switchOn.length}
            <button class="btn btn-small" disabled={$mibStore.isLoading} on:click={() => setSwitched(actions.switchOn, true)}>
              {$_('mibLibrary.switchOn')} ({actions.switchOn.length})
            </button>
          {/if}
          {#if actions.switchOff.length}
            <button class="btn btn-small secondary" disabled={$mibStore.isLoading} on:click={() => setSwitched(actions.switchOff, false)}>
              {$_('mibLibrary.switchOff')} ({actions.switchOff.length})
            </button>
          {/if}
          {#if actions.exportable.length}
            <button class="btn btn-small secondary" on:click={() => exportWithDeps(actions.exportable)}>
              <Icon name="download" size={13} /> {$_('mibLibrary.exportDeps')}
            </button>
          {/if}
          <button class="btn btn-small tertiary" on:click={() => (selected = [])}>{$_('mibLibrary.clearSelection')}</button>
        </div>
      {/if}

      {#if failure}
        <p class="failure">{$_('mibLibrary.searchFailed', { values: { error: failure } })}</p>
      {:else if !rows.length && !searching}
        <p class="empty-state">{text || vendor || state ? $_('mibLibrary.empty') : $_('mibLibrary.emptyLibrary')}</p>
        {#if lackingShown.length}
          <div class="lacking">
            <p class="hint">{$_('mibLibrary.symbols.lacking')}</p>
            <div class="lacking-actions">
              {#each lackingShown as s (s.id)}
                <button class="btn btn-small secondary" disabled={!!downloading} on:click={() => downloadSymbols(s)}>
                  <Icon name={downloading === s.id ? 'loader-circle' : 'download'} size={13} class={downloading === s.id ? 'icon-spin' : ''} />
                  {s.mb ? $_('mibLibrary.symbols.downloadSized', { values: { name: s.name, mb: s.mb } })
                    : $_('mibLibrary.symbols.download', { values: { name: s.name } })}
                </button>
              {/each}
            </div>
          </div>
        {/if}
      {/if}

      <ul class="rows">
        {#each rows as row (row.module)}
          <li class="row" class:current={row.module === current} class:ticked={selected.includes(row.module)}>
            <input type="checkbox" checked={selected.includes(row.module)}
              aria-label={$_('mibLibrary.selectModule', { values: { module: row.module } })}
              on:change={() => (selected = toggled(selected, row.module))} />
            <button class="row-main" on:click={() => pick(row.module)}>
              <span class="state-icon state-{row.state}" title={$_('mibLibrary.state.' + row.state)}>
                <Icon name={STATE_ICONS[row.state]} size={14} />
              </span>
              <span class="names" class:found={!!row.symbol}>
                <span class="module" title={row.module}>{row.module}</span>
                {#if row.symbol}
                  <span class="symbol" title={row.symbol.oid ? `${row.symbol.name} ${row.symbol.oid}` : row.symbol.name}>
                    <Icon name="tag" size={12} />
                    <span class="symbol-name">{row.symbol.name}</span>
                    {#if row.symbol.oid}<span class="symbol-oid">{row.symbol.oid}</span>{/if}
                    {#if row.symbol.more > 0}
                      <span class="symbol-more">{$_('mibLibrary.symbols.more', { values: { count: row.symbol.more } })}</span>
                    {/if}
                  </span>
                {/if}
              </span>
              {#if !row.symbol && shownFile(row)}
                <span class="file">{shownFile(row)}</span>
              {/if}
              <span class="meta">
                {#if row.state === 'index' && row.copies?.length}<span class="source-name">{row.copies[0].sourceName}</span>{/if}
                {#if row.vendor}<span class="vendor-name">{row.vendor}</span>{/if}
                {#if row.importedBy > 0}
                  <span class="imported">{$_('mibLibrary.importedByCount', { values: { count: row.importedBy } })}</span>
                {/if}
              </span>
            </button>
          </li>
        {/each}
      </ul>

      {#if rows.length < total}
        <button class="btn btn-small secondary more" disabled={searching} on:click={() => search(rows.length)}>
          {$_('mibLibrary.more')}
        </button>
      {/if}
    </div>

    <div class="detail-pane">
      {#if current}
        <ModuleDetail module={current} row={currentRow} {generation} {mibFolder} {origins} {roll}
          busy={$mibStore.isLoading}
          {fetching}
          onFetch={fetchModules}
          onSelect={pick}
          onSwitch={setSwitched}
          onEditor={openInEditor}
          onTree={showInTree}
          onExport={exportWithDeps} />
      {:else}
        <p class="empty-state">{$_('mibLibrary.choose')}</p>
      {/if}
    </div>
  </div>
</div>

{#if fetchResult}
  <FetchResult summary={fetchResult.summary} report={fetchResult.report} onSelect={pick} on:close={() => (fetchResult = null)} />
{/if}

<style>
  .library {
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
    height: 100%;
    min-height: 0;
  }

  .toolbar {
    display: flex;
    align-items: center;
    gap: var(--space-sm);
  }

  .search {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 8px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-sm);
    background-color: var(--bg-light-color);
    color: var(--text-muted);
  }

  .search input {
    flex: 1;
    border: none;
    background: transparent;
    padding: 6px 0;
    color: var(--text-color);
    outline: none;
  }

  .vendor {
    width: 14em;
    padding: 6px 8px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-sm);
    background-color: var(--bg-light-color);
    color: var(--text-color);
  }

  .scope {
    display: inline-flex;
    flex-shrink: 0;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-sm);
    overflow: hidden;
  }

  .scope button {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 5px 10px;
    border: none;
    background: transparent;
    color: var(--text-muted);
    cursor: pointer;
    font: inherit;
    font-size: 0.85em;
  }

  .scope button + button {
    border-left: 1px solid var(--border-color);
  }

  .scope button.active {
    background-color: var(--accent-subtle-medium);
    color: var(--text-color);
  }

  .source {
    max-width: 12em;
    padding: 5px 6px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-sm);
    background-color: var(--bg-light-color);
    color: var(--text-color);
  }

  .hint.warn {
    color: var(--warning-color);
  }

  .link {
    padding: 0;
    border: none;
    background: none;
    color: var(--accent-color);
    cursor: pointer;
    font: inherit;
  }

  .source-name {
    color: var(--accent-color);
  }

  .states {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .chip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 3px 10px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-full);
    background: transparent;
    color: var(--text-color);
    cursor: pointer;
    font-size: 0.85em;
  }

  .chip.active {
    border-color: var(--accent-color);
    background-color: var(--accent-subtle);
  }

  .chip .n {
    color: var(--text-muted);
    font-variant-numeric: tabular-nums;
  }

  .hint {
    margin: 0;
    color: var(--text-muted);
    font-size: 0.85em;
  }

  .body {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: minmax(280px, 2fr) minmax(320px, 3fr);
    gap: var(--space-sm);
  }

  .list-pane,
  .detail-pane {
    min-height: 0;
    overflow-y: auto;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-md);
    background-color: var(--bg-light-color);
  }

  .list-pane {
    display: flex;
    flex-direction: column;
  }

  .list-head {
    position: sticky;
    top: 0;
    z-index: 1;
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border-color);
    background-color: var(--bg-light-color);
    font-size: 0.85em;
    color: var(--text-muted);
  }

  .select-all {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    cursor: pointer;
  }

  .selection {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border-color);
    background-color: var(--accent-subtle);
    font-size: 0.85em;
  }

  .failure {
    margin: 10px;
    color: var(--error-color);
  }

  .rows {
    list-style: none;
    margin: 0;
    padding: 0;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 0 0 10px;
    border-bottom: 1px solid var(--border-color);
  }

  .row.current {
    background-color: var(--accent-subtle-medium);
  }

  .row.ticked:not(.current) {
    background-color: var(--accent-subtle);
  }

  .row-main {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 10px 6px 0;
    border: none;
    background: transparent;
    color: var(--text-color);
    text-align: left;
    cursor: pointer;
    font: inherit;
  }

  .row-main:hover .module {
    color: var(--accent-color);
  }

  .module {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    font-weight: 500;
    white-space: nowrap;
  }

  .file {
    flex-shrink: 2;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--text-muted);
    font-size: 0.85em;
  }

  .names {
    min-width: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .names.found {
    flex: 1;
  }

  .names .module {
    max-width: 100%;
  }

  /* On a line of its own, under the module: what the row was found by. */
  .symbol {
    min-width: 0;
    max-width: 100%;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    overflow: hidden;
    white-space: nowrap;
    color: var(--text-muted);
    font-size: 0.85em;
  }

  /* The name whole up to most of the line, the OID in what is left; the
     count stays. */
  .symbol-name {
    flex-shrink: 0;
    max-width: calc(100% - 8em);
    overflow: hidden;
    text-overflow: ellipsis;
    color: var(--text-color);
    font-family: 'Courier New', monospace;
  }

  .symbol-oid {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    font-family: 'Courier New', monospace;
  }

  .symbol-more {
    flex-shrink: 0;
  }

  .lacking {
    padding: 0 10px;
  }

  .lacking-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .lacking-actions .btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .meta {
    flex-shrink: 0;
    margin-left: auto;
    display: inline-flex;
    gap: 8px;
    white-space: nowrap;
    color: var(--text-muted);
    font-size: 0.8em;
  }

  .vendor-name {
    max-width: 12em;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .state-icon {
    display: inline-flex;
  }

  .state-loaded {
    color: var(--success-color);
  }

  .state-error,
  .state-missing {
    color: var(--warning-color);
  }

  .state-failed {
    color: var(--error-color);
  }

  .state-off,
  .state-builtin {
    color: var(--text-muted);
  }

  .state-index {
    color: var(--accent-color);
  }

  .more {
    margin: 8px auto;
  }
</style>
