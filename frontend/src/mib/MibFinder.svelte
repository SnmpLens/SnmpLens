<script>
  import { createEventDispatcher, onMount } from 'svelte';
  import { get } from 'svelte/store';
  import { _ } from 'svelte-i18n';
  import Icon from '../Icon.svelte';
  import ImportReport from './ImportReport.svelte';
  import { MibIndexFind, MibIndexFetch, GetPersistentMibDirectory, ListMibFiles, MibFileStatuses } from '../../wailsjs/go/app/App';
  import { mibStore, mibDiagnostics } from '../stores/mibStore';
  import { mibPathsStore } from '../stores/mibPathsStore';
  import { requestSettings } from '../stores/settingsRequest';
  import { mibSources } from '../stores/mibSources';
  import { openInLibrary } from '../stores/mibView';
  import { onBackdrop } from '../utils/modal';
  import { buildImportReport, reportNeedsAttention, IMPORTED, REPLACED } from '../utils/importReport';
  import { fetchOutcome, problemKey } from '../utils/mibFinder';

  /**
   * Which module defines an OID, and fetching it (the MIB Workshop, step 4).
   *
   * The search is Go's, from the index SnmpLens embeds, on this machine: no
   * OID leaves it. A fetch brings the module with what it imports, each file
   * checked against the index, and imports it as a drop is imported; then
   * the MIBs are loaded again and the OID asked about again, because only a
   * load says how deep a module goes.
   */
  export let oid = '';

  const dispatch = createEventDispatcher();

  let input = oid;
  let inputEl;
  /** MibIndexFind's answer for the OID asked last. */
  let finding = null;
  let error = '';
  let searching = false;
  /** "source/module" while it is being fetched. */
  let fetching = '';
  /** What the last fetch did: { kind: 'deeper' | 'same' | 'problem', … }. */
  let outcome = null;
  /** The import of the last fetch, when it has something to read. */
  let report = null;

  onMount(() => {
    if (input.trim()) find(input);
    else inputEl?.focus();
  });

  function close() {
    if (!fetching) dispatch('close');
  }

  // The same question in the Library, where every module on the OID's path
  // is listed with its state, and the sources with them.
  function openLibrary(value) {
    const wanted = String(value || '').trim();
    if (!wanted || fetching) return;
    openInLibrary({ text: wanted, sources: true });
    dispatch('close');
  }

  async function find(value) {
    const wanted = String(value || '').trim();
    if (!wanted) return;
    searching = true;
    error = '';
    outcome = null;
    report = null;
    try {
      const answer = await MibIndexFind(wanted, get(mibSources));
      if (!answer) throw new Error(get(_)('mibFinder.noAnswer'));
      finding = answer;
    } catch (e) {
      finding = null;
      error = String(e?.message || e);
    } finally {
      searching = false;
    }
  }

  async function statuses() {
    try {
      return (await MibFileStatuses()) || [];
    } catch (e) {
      console.error('MibFileStatuses failed', e);
      return [];
    }
  }

  async function fetchModule(before, candidate) {
    fetching = `${candidate.source}/${candidate.module}`;
    outcome = null;
    report = null;
    error = '';
    try {
      const res = await MibIndexFetch(candidate.source, candidate.module, get(mibSources));
      if (res?.problem) {
        outcome = { kind: 'problem', problem: res.problem };
        return;
      }
      const results = res?.imported || [];
      if (results.some((r) => r.outcome === IMPORTED || r.outcome === REPLACED)) {
        const dir = await GetPersistentMibDirectory();
        mibPathsStore.setDetectedMibs(dir, await ListMibFiles(dir));
        await mibStore.loadSilent();
      }
      const built = buildImportReport(results, get(mibDiagnostics), await statuses());
      report = reportNeedsAttention(built) ? built : null;
      const after = await MibIndexFind(before.oid, get(mibSources));
      finding = after || before;
      outcome = {
        kind: fetchOutcome(before, after),
        module: candidate.module,
        count: (res?.fetched || []).length,
        missing: res?.missing || [],
        named: after?.named || '',
      };
    } catch (e) {
      error = String(e?.message || e);
    } finally {
      fetching = '';
    }
  }
</script>

<!-- Escape on the window: a keydown starts at the field that has focus. -->
<svelte:window on:keydown={(e) => { if (e.key === 'Escape') close(); }} />

<div class="modal-overlay" on:click={onBackdrop(close)} role="presentation">
  <div class="finder" role="dialog" aria-modal="true" aria-labelledby="mib-finder-title" tabindex="-1">
    <div class="finder-header">
      <span class="finder-title" id="mib-finder-title"><Icon name="package" size={16} /> {$_('mibFinder.title')}</span>
      <button class="btn btn-small" on:click={close} disabled={!!fetching} aria-label={$_('common.close')}>&times;</button>
    </div>

    <div class="finder-body">
      <form class="finder-query" on:submit|preventDefault={() => find(input)}>
        <input
          class="mono"
          bind:this={inputEl}
          bind:value={input}
          placeholder="1.3.6.1.4.1.9.9.109.1.1.1.1.8.1"
          aria-label={$_('mibFinder.oidLabel')}
          spellcheck="false"
        />
        <button class="btn" type="submit" disabled={searching || !!fetching || !input.trim()}>
          <Icon name="search" size={14} /> {$_('mibFinder.find')}
        </button>
      </form>
      <p class="finder-muted">{$_('mibFinder.local')}</p>

      {#if error}
        <p class="finder-outcome bad">{error}</p>
      {/if}
      {#if searching}
        <p class="finder-muted">{$_('mibFinder.searching')}</p>
      {/if}

      {#if outcome}
        {#if outcome.kind === 'problem'}
          <div class="finder-outcome bad">
            <div>{$_('mibFinder.problem.' + problemKey(outcome.problem.reason), { values: { module: outcome.problem.module } })}</div>
            <div class="finder-detail mono">{outcome.problem.source}: {outcome.problem.path} — {outcome.problem.detail}</div>
            <div>{$_('mibFinder.nothingImported')}</div>
          </div>
        {:else}
          <div class="finder-outcome" class:good={outcome.kind === 'deeper'} class:warn={outcome.kind !== 'deeper'}>
            {$_('mibFinder.fetched', { values: { count: outcome.count, module: outcome.module } })}
            {#if outcome.kind === 'deeper'}
              {$_('mibFinder.nowNamed', { values: { name: outcome.named } })}
            {:else}
              {$_('mibFinder.stillNamed', { values: { name: outcome.named || '—' } })}
            {/if}
          </div>
          {#if outcome.missing.length > 0}
            <p class="finder-muted">{$_('mibFinder.missing', { values: { modules: outcome.missing.join(', ') } })}</p>
          {/if}
        {/if}
      {/if}

      {#if report}
        <ImportReport {report} />
      {/if}

      {#if finding && !searching}
        <p class="finder-named">
          {#if finding.named}
            {$_('mibFinder.named', { values: { name: finding.named, at: finding.at } })}
          {:else}
            {$_('mibFinder.notNamed')}
          {/if}
        </p>

        {#if finding.asked === 0}
          <div class="finder-outcome warn">
            {$_('mibFinder.allOff')}
            <button class="btn btn-small secondary" on:click={() => { requestSettings('mibs'); dispatch('close'); }}>
              {$_('mibFinder.openSettings')}
            </button>
          </div>
        {:else if (finding.candidates || []).length === 0}
          {#if !outcome || outcome.kind === 'same'}
            <p class="finder-muted">{$_('mibFinder.none')}</p>
          {/if}
        {:else}
          <ul class="candidates">
            {#each finding.candidates as c (c.source + '/' + c.module)}
              <li class="candidate" class:deepest={c.deepest}>
                <div class="candidate-text">
                  <div class="candidate-main">
                    <span class="candidate-module">{c.module}</span>
                    {#if c.deepest}<span class="badge">{$_('mibFinder.likeliest')}</span>{/if}
                    <span class="finder-muted">{c.sourceName}</span>
                  </div>
                  <div class="candidate-detail">
                    <span class="mono">{$_('mibFinder.startsAt', { values: { oid: c.subtree } })}</span>
                    {#if (c.also || []).length > 0}
                      <span>{$_('mibFinder.also', { values: { sources: c.also.join(', ') } })}</span>
                    {/if}
                    {#if c.errors > 0}
                      <span class="warn-text">{$_('mibFinder.errors', { values: { count: c.errors } })}</span>
                    {/if}
                  </div>
                </div>
                <div class="candidate-action">
                  {#if c.inLibrary}
                    <span class="finder-muted">{$_('mibFinder.inLibrary')}</span>
                    <button class="btn btn-small secondary" on:click={() => { requestSettings('mibs'); dispatch('close'); }}>
                      {$_('mibFinder.openSettings')}
                    </button>
                  {:else}
                    <button class="btn btn-small" disabled={!!fetching} on:click={() => fetchModule(finding, c)}>
                      <Icon name="download" size={14} />
                      {fetching === c.source + '/' + c.module ? $_('mibFinder.fetching') : $_('mibFinder.fetch')}
                    </button>
                  {/if}
                </div>
              </li>
            {/each}
          </ul>
        {/if}
        <p class="finder-foot">{$_('mibFinder.indexOf', { values: { date: String(finding.indexBuilt || '').slice(0, 10) } })}</p>
      {/if}
    </div>

    <div class="finder-footer">
      <button class="btn btn-small secondary" on:click={() => openLibrary(finding?.oid || input)}
        disabled={!!fetching || !(finding?.oid || input.trim())}>
        <Icon name="layers" size={13} /> {$_('mibFinder.openInLibrary')}
      </button>
      <button class="btn btn-small" on:click={close} disabled={!!fetching}>{$_('common.close')}</button>
    </div>
  </div>
</div>

<style>
  .modal-overlay {
    position: fixed;
    inset: 0;
    background-color: var(--backdrop-color-strong);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 1000;
  }

  .finder {
    background: var(--bg-light-color);
    border: 1px solid var(--border-color);
    border-radius: var(--radius-lg);
    width: 680px;
    max-width: calc(100vw - 32px);
    max-height: 80vh;
    display: flex;
    flex-direction: column;
  }

  .finder-header,
  .finder-footer {
    display: flex;
    align-items: center;
    padding: 10px 16px;
  }

  .finder-header {
    justify-content: space-between;
    border-bottom: 1px solid var(--border-color);
  }

  .finder-footer {
    justify-content: flex-end;
    gap: 8px;
    border-top: 1px solid var(--border-color);
  }

  .finder-footer .btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .finder-title {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-weight: 700;
  }

  .finder-body {
    padding: 14px 16px;
    overflow-y: auto;
  }

  .finder-query {
    display: flex;
    gap: 8px;
  }

  .finder-query input {
    flex: 1;
    min-width: 0;
  }

  .finder-query .btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .mono {
    font-family: 'Courier New', monospace;
  }

  .finder-muted {
    color: var(--text-muted);
    font-size: 0.9em;
    margin: 6px 0;
  }

  .finder-named {
    margin: 12px 0 8px;
  }

  .finder-outcome {
    margin: 10px 0;
    padding: 8px 10px;
    border-radius: var(--radius-md, 4px);
    border: 1px solid var(--border-color);
    line-height: 1.5;
  }

  .finder-outcome.good {
    border-color: var(--success-color);
  }

  .finder-outcome.warn {
    border-color: var(--warning-color);
  }

  .finder-outcome.bad {
    border-color: var(--error-color);
  }

  .finder-detail {
    font-size: 0.85em;
    color: var(--text-muted);
    word-break: break-all;
  }

  .candidates {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .candidate {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    padding: 8px 10px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-md, 4px);
  }

  .candidate.deepest {
    border-color: var(--accent-color);
  }

  .candidate-text {
    min-width: 0;
  }

  .candidate-main {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 8px;
  }

  .candidate-module {
    font-weight: 600;
  }

  .candidate-detail {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    font-size: 0.85em;
    color: var(--text-muted);
    margin-top: 2px;
  }

  .candidate-action {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-shrink: 0;
  }

  .candidate-action .btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .badge {
    font-size: 0.75em;
    padding: 1px 6px;
    border-radius: 8px;
    background: var(--accent-color);
    color: var(--bg-color);
  }

  .warn-text {
    color: var(--warning-color);
  }

  .finder-foot {
    margin: 12px 0 0;
    font-size: 0.85em;
    color: var(--text-muted);
  }
</style>
