<script>
  import { onMount } from 'svelte';
  import { _ } from 'svelte-i18n';
  import Icon from '../Icon.svelte';
  import { MibIndexSources, MibIndexUpdate } from '../../wailsjs/go/app/App';
  import { mibSources } from '../stores/mibSources';
  import { orderedSources, askedCount } from '../utils/mibSources';

  /**
   * Settings → MIB → Sources (design/mib-workshop.md, step 5): the sources the
   * MIB finder asks, in the order their copies are preferred, and the index
   * that answers — the one this version carries, or a newer one downloaded.
   *
   * The preferences are the renderer's (stores/mibSources.js); Go describes
   * the index (MibIndexSources) and takes a newer one (MibIndexUpdate).
   */

  let info = null;
  let error = '';
  let updating = false;
  /** What the last check for a newer index said. */
  let update = null;

  $: rows = orderedSources(info?.sources, $mibSources);
  $: asked = askedCount(info?.sources, $mibSources);

  onMount(refresh);

  async function refresh() {
    try {
      info = await MibIndexSources();
      error = '';
    } catch (e) {
      error = String(e?.message || e);
    }
  }

  async function checkForNewer() {
    updating = true;
    update = null;
    try {
      const res = await MibIndexUpdate();
      update = { kind: res?.updated ? 'taken' : 'latest', built: res?.built || '', latest: res?.latest || '' };
      if (res?.updated) await refresh();
    } catch (e) {
      update = { kind: 'failed', error: String(e?.message || e) };
    } finally {
      updating = false;
    }
  }

  function day(rfc3339) {
    return String(rfc3339 || '').slice(0, 10);
  }

  function short(commit) {
    return String(commit || '').slice(0, 7);
  }
</script>

<fieldset>
  <legend><Icon name="package" size={15} /> {$_('settings.mibs.sources.title')}</legend>
  <p class="hint">{$_('settings.mibs.sources.intro')}</p>

  {#if error}
    <p class="note bad">{error}</p>
  {/if}

  {#if info}
    <div class="index-line">
      <span>
        {#if info.origin === 'downloaded'}
          {$_('settings.mibs.sources.indexDownloaded', { values: { date: day(info.built), embedded: day(info.embeddedBuilt) } })}
        {:else}
          {$_('settings.mibs.sources.indexEmbedded', { values: { date: day(info.built) } })}
        {/if}
      </span>
      <button class="btn-small" on:click={checkForNewer} disabled={updating}>
        {#if updating}<Icon name="loader-circle" class="icon-spin" size={14} />{:else}<Icon name="refresh-cw" size={14} />{/if}
        {$_('settings.mibs.sources.checkNewer')}
      </button>
    </div>
    {#if info.problem}
      <p class="note warn">{$_('settings.mibs.sources.setAside', { values: { problem: info.problem } })}</p>
    {/if}
    {#if update}
      <p class="note" class:good={update.kind === 'taken'} class:bad={update.kind === 'failed'}>
        {#if update.kind === 'taken'}
          {$_('settings.mibs.sources.taken', { values: { date: day(update.built) } })}
        {:else if update.kind === 'latest'}
          {$_('settings.mibs.sources.latest', { values: { date: day(update.built) } })}
        {:else}
          {$_('settings.mibs.sources.updateFailed', { values: { error: update.error } })}
        {/if}
      </p>
    {/if}

    {#if asked === 0}
      <p class="note warn">{$_('settings.mibs.sources.allOff')}</p>
    {/if}

    <ol class="sources">
      {#each rows as s, i (s.id)}
        <li class="source" class:off={!s.on}>
          <input
            type="checkbox"
            checked={s.on}
            on:change={(e) => mibSources.setOn(s.id, e.currentTarget.checked)}
            aria-label={$_('settings.mibs.sources.askLabel', { values: { name: s.name } })}
          />
          <div class="source-text">
            <div class="source-main">
              <span class="source-name">{s.name}</span>
              <span class="hint">{$_('settings.mibs.sources.modules', { values: { count: s.modules } })}</span>
            </div>
            <div class="hint mono" title={s.url}>{s.repo} @ {short(s.commit)}</div>
            {#if s.licence}<div class="hint licence">{s.licence}</div>{/if}
          </div>
          <div class="source-move">
            <button class="btn-small" on:click={() => mibSources.move(info.sources, s.id, -1)} disabled={i === 0}
              title={$_('settings.mibs.sources.up')} aria-label={$_('settings.mibs.sources.up')}><Icon name="chevron-up" size={14} /></button>
            <button class="btn-small" on:click={() => mibSources.move(info.sources, s.id, 1)} disabled={i === rows.length - 1}
              title={$_('settings.mibs.sources.down')} aria-label={$_('settings.mibs.sources.down')}><Icon name="chevron-down" size={14} /></button>
          </div>
        </li>
      {/each}
    </ol>
    <p class="hint">{$_('settings.mibs.sources.orderHint')}</p>
  {:else if !error}
    <p class="hint">{$_('common.loading')}</p>
  {/if}
</fieldset>

<style>
  fieldset {
    border: 1px solid var(--border-color);
    border-radius: 6px;
    padding: 20px;
    margin-bottom: 20px;
    min-width: 0;
  }

  legend {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 0 10px;
    color: var(--text-color);
    font-weight: 500;
    font-size: 1.1em;
  }

  .hint {
    color: var(--text-muted);
    font-size: 0.8rem;
    margin: 0 0 8px;
  }

  .mono {
    font-family: 'Courier New', monospace;
  }

  .index-line {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin: 10px 0;
  }

  .btn-small {
    padding: 4px 8px;
    font-size: 0.8em;
    background-color: transparent;
    border: 1px solid var(--border-color);
    color: var(--text-color);
    border-radius: 3px;
    cursor: pointer;
    transition: all 0.2s;
  }

  .btn-small:hover:not(:disabled) {
    background-color: var(--hover-overlay-medium);
    border-color: var(--accent-color);
  }

  .btn-small:disabled {
    opacity: 0.4;
    cursor: default;
  }

  .index-line .btn-small {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }

  .note {
    margin: 8px 0;
    padding: 6px 10px;
    border: 1px solid var(--border-color);
    border-radius: 4px;
    font-size: 0.85rem;
    word-break: break-word;
  }

  .note.good {
    border-color: var(--success-color);
  }

  .note.warn {
    border-color: var(--warning-color);
  }

  .note.bad {
    border-color: var(--error-color);
  }

  .sources {
    list-style: none;
    margin: 10px 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .source {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 8px 10px;
    border: 1px solid var(--border-color);
    border-radius: 4px;
  }

  .source.off .source-text {
    opacity: 0.55;
  }

  .source input[type='checkbox'] {
    width: auto;
    margin-top: 3px;
    cursor: pointer;
  }

  .source-text {
    flex: 1;
    min-width: 0;
  }

  .source-text .hint {
    margin: 2px 0 0;
  }

  .source-main {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 8px;
  }

  .source-name {
    font-weight: 600;
  }

  .licence {
    font-style: italic;
  }

  .source-move {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .source-move .btn-small {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 2px 4px;
  }
</style>
