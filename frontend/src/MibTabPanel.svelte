<script>
  import { _ } from 'svelte-i18n';
  import Icon from './Icon.svelte';
  import MibEditorPanel from './MibEditorPanel.svelte';
  import MibLibraryPanel from './MibLibraryPanel.svelte';
  import { mibView } from './stores/mibView';
  import { mibEditorStore } from './stores/mibEditorStore';

  // The MIB tab (Ctrl+7): the Library, which lists modules, and the Editor,
  // which shows one file's text (design/mib-library.md). The editor's buffer
  // lives in mibEditorStore, so switching views loses nothing.
</script>

<div class="mib-tab">
  <div class="views" aria-label={$_('mibLibrary.views')} role="group">
    <button class="view-btn" class:active={$mibView === 'library'} aria-pressed={$mibView === 'library'}
      on:click={() => mibView.set('library')}>
      <Icon name="layers" size={14} /> {$_('mibLibrary.viewLibrary')}
    </button>
    <button class="view-btn" class:active={$mibView === 'editor'} aria-pressed={$mibView === 'editor'}
      on:click={() => mibView.set('editor')}>
      <Icon name="pencil" size={14} /> {$_('mibLibrary.viewEditor')}
      {#if $mibEditorStore.source}
        <span class="open-file">{$mibEditorStore.source.name}</span>
      {/if}
      {#if $mibEditorStore.source && $mibEditorStore.buffer !== $mibEditorStore.source.content}
        <span class="unsaved-dot" title={$_('mibEditor.unsaved')}></span>
      {/if}
    </button>
  </div>

  <div class="view">
    {#if $mibView === 'editor'}
      <MibEditorPanel />
    {:else}
      <MibLibraryPanel />
    {/if}
  </div>
</div>

<style>
  .mib-tab {
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
    height: 100%;
    min-height: 0;
  }

  .views {
    display: flex;
    gap: 2px;
    align-self: flex-start;
    padding: 2px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-md);
    background-color: var(--bg-light-color);
  }

  .view-btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 4px 12px;
    border: none;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--text-muted);
    cursor: pointer;
    font-size: 0.9em;
  }

  .view-btn:hover {
    color: var(--text-color);
  }

  .view-btn.active {
    background-color: var(--bg-color);
    color: var(--text-color);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.15);
  }

  .open-file {
    max-width: 16em;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 0.85em;
    color: var(--text-muted);
  }

  .unsaved-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background-color: var(--accent-color);
    display: inline-block;
  }

  .view {
    flex: 1;
    min-height: 0;
  }
</style>
