<script>
  import { _ } from 'svelte-i18n';
  import Dialog from '../mibeditor/Dialog.svelte';
  import ImportReport from '../mib/ImportReport.svelte';
  import { problemKey } from '../utils/mibFinder';

  // What a fetch from the Library did, when there is something to read: a
  // file that was not the one the index names, a source that could not be
  // reached, imports no source holds, and the import's own report. A fetch
  // that simply worked says so in a notification and opens nothing.

  /** fetchSummary's answer (utils/mibLibrary.js). */
  export let summary;
  /** buildImportReport's, when it needs attention; null otherwise. */
  export let report = null;
  export let onSelect = () => {};
</script>

<Dialog title={$_('mibLibrary.fetch.title')} icon="download" width={720} on:close>
  {#if summary.done.length}
    <p class="line good">{$_('mibLibrary.fetch.done', { values: { count: summary.done.length, files: summary.files } })}</p>
  {/if}

  {#each summary.problems as p (p.module)}
    <div class="line bad">
      <div>{$_('mibFinder.problem.' + problemKey(p.reason), { values: { module: p.module } })}</div>
      <div class="detail">{p.source}: {p.path} — {p.detail}</div>
      <div>{$_('mibFinder.nothingImported')}</div>
    </div>
  {/each}

  {#each summary.errors as e (e.module)}
    <div class="line bad">
      <div>{$_('mibLibrary.fetch.failed', { values: { module: e.module } })}</div>
      <div class="detail">{e.error}</div>
    </div>
  {/each}

  {#if summary.missing.length}
    <div class="line warn">
      {$_('mibLibrary.fetch.missing', { values: { count: summary.missing.length } })}
      <span class="modules">
        {#each summary.missing as m (m)}
          <button class="chip" on:click={() => onSelect(m)}>{m}</button>
        {/each}
      </span>
    </div>
  {/if}

  {#if report}
    <ImportReport {report} />
  {/if}
</Dialog>

<style>
  .line {
    margin: 0 0 10px;
    padding: 8px 10px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-md, 4px);
    line-height: 1.5;
  }

  .line.good {
    border-color: var(--success-color);
  }

  .line.warn {
    border-color: var(--warning-color);
  }

  .line.bad {
    border-color: var(--error-color);
  }

  .detail {
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 0.85em;
    color: var(--text-muted);
    word-break: break-all;
  }

  .modules {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-top: 6px;
  }

  .chip {
    padding: 2px 8px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-full);
    background: transparent;
    color: var(--text-color);
    cursor: pointer;
    font: inherit;
    font-size: 0.85em;
  }

  .chip:hover {
    border-color: var(--accent-color);
  }
</style>
