<script>
  import { onMount } from 'svelte';
  import { _ } from 'svelte-i18n';
  import { get } from 'svelte/store';
  import { mibStore } from '../stores/mibStore';
  import { mibPathsStore } from '../stores/mibPathsStore';
  import { mibStatusStore } from '../stores/mibStatusStore';
  import { notificationStore } from '../stores/notifications';
  import { openInLibrary } from '../stores/mibView';
  import Icon from '../Icon.svelte';
  import MibSources from './MibSources.svelte';
  import { BrowseDialog, ListMibFiles, ListMibFolders, OpenFolder, ListSystemMibDirectories } from '../../wailsjs/go/app/App';
  import { countVerdicts, LEVELS, ICONS as VERDICT_ICONS } from '../utils/mibVerdict';
  import { stateOfVerdict } from '../utils/mibLibrary';

  export let defaultMibPath;

  // What is set once: the folders the MIBs load from and the sources of the
  // index (MibSources). Which module loaded and why another did not, a file
  // switched on or off, what imports what: the MIB tab's Library, which reads
  // the same verdicts (design/mib-library.md). Two screens judging the same
  // files is what the single verdict was made to end.

  // The verdicts of the loaded files, counted: each count opens the Library
  // at the modules in that state. A file another one declaring its module was
  // loaded instead of is no module's.
  $: verdictCounts = countVerdicts(loadedVerdicts($mibStatusStore));

  function loadedVerdicts(statuses) {
    return (Array.isArray(statuses) ? statuses : []).filter((s) => s && s.loaded && !s.duplicate && s.verdict).map((s) => s.verdict);
  }

  let newMibPath = '';

  // Folders other software installed MIBs into (net-snmp's), offered until
  // added; Go finds the ones that exist and hold files (mibsystem.go).
  let systemDirs = [];
  $: offeredSystemDirs = notYetAdded(systemDirs, $mibPathsStore.customPaths);

  function notYetAdded(dirs, added) {
    return (dirs || []).filter((d) => !(added || []).includes(d.path));
  }

  async function addSystemDir(path) {
    mibPathsStore.addPath(path);
    await scanAddedFolders();
  }

  onMount(() => {
    mibPathsStore.load();
    if (defaultMibPath) {
      scanPathForMibs(defaultMibPath);
    }
    scanAddedFolders();
    Promise.resolve(ListSystemMibDirectories())
      .then((dirs) => { systemDirs = dirs || []; })
      .catch(() => { systemDirs = []; });
  });

  async function handleBrowseFolder() {
    try {
      const selectedPath = await BrowseDialog();
      if (selectedPath && selectedPath.trim()) {
        newMibPath = selectedPath.trim();
      }
    } catch (e) {
      console.error('Failed to open directory picker:', e);
      const path = prompt('Enter the full path to your MIB directory:');
      if (path && path.trim()) {
        newMibPath = path.trim();
      }
    }
  }

  async function handleAddPath() {
    if (newMibPath && newMibPath.trim()) {
      mibPathsStore.addPath(newMibPath.trim());
      await scanAddedFolders();
      newMibPath = '';
    }
  }

  async function scanPathForMibs(path) {
    try {
      const mibs = await ListMibFiles(path);
      mibPathsStore.setDetectedMibs(path, mibs);
    } catch (e) {
      console.error('Failed to scan path for MIBs:', e);
      mibPathsStore.setDetectedMibs(path, []);
    }
  }

  // The added folders there is too much in to be read whole.
  let partial = [];

  // Every added folder, listed with the folders under it. All of them each
  // time: one inside another is listed on its own, so adding or removing it
  // changes what the other holds.
  async function scanAddedFolders() {
    try {
      const folders = (await ListMibFolders(get(mibPathsStore).customPaths)) || [];
      for (const f of folders) mibPathsStore.setDetectedMibs(f.path, f.files);
      partial = folders.filter((f) => f.partial).map((f) => f.path);
    } catch (e) {
      console.error('Failed to list the added folders:', e);
    }
  }

  // Shown in the system's file manager: the quickest way to drop a vendor MIB
  // in, take a backup, or see what the Library is reading.
  async function openFolder(path) {
    if (!path) return;
    try {
      await OpenFolder(path);
    } catch (e) {
      notificationStore.add(String(e), 'error');
    }
  }

  function handleRemovePath(path) {
    const t = get(_);
    if (confirm(t('settings.mibs.removeConfirm', { values: { path } }))) {
      mibPathsStore.removePath(path);
      scanAddedFolders();
    }
  }
</script>

<fieldset>
  <legend><Icon name="layers" size={15} /> {$_('settings.mibs.libraryTitle')}</legend>
  <div class="library-link">
    <div class="library-text">
      <p class="hint">{$_('settings.mibs.libraryHint')}</p>
      <div class="verdicts">
        {#each LEVELS as level}
          {#if verdictCounts[level] > 0}
            <button class="verdict-count {level}" on:click={() => openInLibrary({ state: stateOfVerdict(level) })}>
              <Icon name={VERDICT_ICONS[level]} size={13} />
              {$_('settings.mibs.verdict.' + level, { values: { count: verdictCounts[level] } })}
            </button>
          {/if}
        {/each}
      </div>
    </div>
    <button class="btn" on:click={() => openInLibrary()}><Icon name="layers" size={15} /> {$_('settings.mibs.openLibrary')}</button>
  </div>
</fieldset>

<fieldset>
  <legend><Icon name="folder" size={15} /> {$_('settings.mibs.directoriesTitle')}</legend>

  <!-- Default MIB Path -->
  <div class="mib-path-item default">
    <div class="path-header">
      <span class="path-badge">{$_('settings.mibs.default')}</span>
      <span class="path-text" title={defaultMibPath}>{defaultMibPath || $_('common.loading')}</span>
      <button class="btn-small btn-folder" on:click={() => openFolder(defaultMibPath)} disabled={!defaultMibPath}
        title={$_('settings.mibs.openFolderHint')}>
        <Icon name="folder-open" size={14} /> {$_('settings.mibs.openFolder')}
      </button>
    </div>
    {#if $mibPathsStore.detectedMibs[defaultMibPath]}
      <div class="mib-list-header">
        <span>{$_('settings.mibs.mibsDetected', { values: { count: $mibPathsStore.detectedMibs[defaultMibPath].length } })}</span>
        <div class="mib-actions">
          <button class="btn-small" on:click={() => mibPathsStore.enableAllInPath(defaultMibPath)}>{$_('common.enableAll')}</button>
          <button class="btn-small" on:click={() => mibPathsStore.disableAllInPath(defaultMibPath)}>{$_('common.disableAll')}</button>
        </div>
      </div>
    {/if}
  </div>

  <!-- Custom MIB Paths -->
  {#each $mibPathsStore.customPaths as customPath}
    <div class="mib-path-item">
      <div class="path-header">
        <span class="path-badge custom">{$_('settings.mibs.custom')}</span>
        <span class="path-text" title={customPath}>{customPath}</span>
        <button class="btn-small btn-folder" on:click={() => openFolder(customPath)} title={$_('settings.mibs.openFolderHint')}>
          <Icon name="folder-open" size={14} /> {$_('settings.mibs.openFolder')}
        </button>
        <button class="btn-remove" on:click={() => handleRemovePath(customPath)} title={$_('common.remove')}><Icon name="x" size={14} /></button>
      </div>
      {#if $mibPathsStore.detectedMibs[customPath]}
        <div class="mib-list-header">
          <span>{$_('settings.mibs.mibsDetected', { values: { count: $mibPathsStore.detectedMibs[customPath].length } })}</span>
          <div class="mib-actions">
            <button class="btn-small" on:click={() => mibPathsStore.enableAllInPath(customPath)}>{$_('common.enableAll')}</button>
            <button class="btn-small" on:click={() => mibPathsStore.disableAllInPath(customPath)}>{$_('common.disableAll')}</button>
          </div>
        </div>
      {/if}
      {#if partial.includes(customPath)}
        <p class="partial"><Icon name="triangle-alert" size={13} /> {$_('settings.mibs.partial')}</p>
      {/if}
    </div>
  {/each}

  <!-- Add New Path -->
  <div class="add-path-section">
    <h4>{$_('settings.mibs.addCustomTitle')}</h4>
    <div class="add-path-form">
      <input
        type="text"
        placeholder={$_('settings.mibs.addPlaceholder')}
        bind:value={newMibPath}
        on:keydown={(e) => e.key === 'Enter' && handleAddPath()}
      />
      <button class="btn secondary" on:click={handleBrowseFolder}><Icon name="folder-open" size={15} /> {$_('common.browse')}</button>
      <button class="btn" on:click={handleAddPath} disabled={!newMibPath.trim()}><Icon name="plus" size={15} /> {$_('common.add')}</button>
    </div>
    <p class="hint">{$_('settings.mibs.addHint')}</p>

    {#if offeredSystemDirs.length > 0}
      <div class="system-dirs">
        <h5>{$_('settings.mibs.systemTitle')}</h5>
        <p class="hint">{$_('settings.mibs.systemHint')}</p>
        {#each offeredSystemDirs as dir (dir.path)}
          <div class="system-dir">
            <span class="path-text" title={dir.path}>{dir.path}</span>
            <span class="hint">{$_('settings.mibs.systemFiles', { values: { count: dir.files } })}</span>
            <button class="btn-small" on:click={() => addSystemDir(dir.path)}><Icon name="plus" size={14} /> {$_('common.add')}</button>
          </div>
        {/each}
      </div>
    {/if}
  </div>

  <!-- Reload All MIBs -->
  <div class="reload-section">
    <button
      class="btn"
      on:click={() => mibStore.load()}
      disabled={$mibStore.isLoading}
      style="width: 100%;"
    >
      {#if $mibStore.isLoading}<Icon name="loader-circle" class="icon-spin" /> {$_('settings.mibs.reloadingAll')}{:else}<Icon name="refresh-cw" /> {$_('settings.mibs.reloadAll')}{/if}
    </button>
    <small class="mib-empty-text">
      {$_('settings.mibs.reloadHint')}
    </small>
  </div>

</fieldset>

<MibSources />

<style>

  .hint {
    color: var(--text-muted);
    font-size: 0.75rem;
  }

  fieldset {
    border: 1px solid var(--border-color);
    border-radius: 6px;
    padding: 20px;
    margin-bottom: 20px;
    /* A fieldset is min-width: min-content by default, in every browser: one
       long load error that does not wrap made the whole settings page as wide
       as the sentence, and the dialog — which does not grow — scrolled
       sideways. */
    min-width: 0;
  }

  legend {
    padding: 0 10px;
    color: var(--text-color);
    font-weight: 500;
    font-size: 1.1em;
  }

  .mib-path-item {
    margin-bottom: 20px;
    border: 1px solid var(--border-color);
    border-radius: 6px;
    overflow: hidden;
  }

  .mib-path-item.default {
    border-color: var(--favorites-border);
  }

  .path-header {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px;
    background-color: var(--hover-overlay);
    border-bottom: 1px solid var(--border-color);
  }

  .path-badge {
    padding: 4px 10px;
    border-radius: 4px;
    font-size: 0.8em;
    font-weight: 600;
    text-transform: uppercase;
  }

  .path-badge {
    background-color: var(--favorites-subtle-strong);
    color: var(--favorites-color);
  }

  .path-badge.custom {
    background-color: var(--accent-subtle-strong);
    color: var(--oid-color);
  }

  .path-text {
    flex-grow: 1;
    min-width: 0;
    font-family: var(--font-mono);
    font-size: 0.9em;
    color: var(--text-color);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .btn-folder {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex-shrink: 0;
    white-space: nowrap;
  }

  .btn-remove {
    background: transparent;
    border: none;
    color: var(--text-muted);
    font-size: 1.2em;
    cursor: pointer;
    padding: 4px 8px;
    border-radius: 4px;
    transition: all 0.2s;
  }

  .btn-remove:hover {
    background-color: var(--error-subtle-strong);
    color: var(--error-color);
  }

  .mib-list-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 8px 12px;
    font-size: 0.9em;
    color: var(--text-dimmed);
  }

  .partial {
    display: flex;
    align-items: baseline;
    gap: 6px;
    margin: 0;
    padding: 0 12px 10px;
    color: var(--warning-color);
    font-size: 0.85em;
  }

  .library-link {
    display: flex;
    align-items: center;
    gap: 16px;
  }

  .library-text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .library-text .hint {
    margin: 0;
    font-size: 0.85rem;
  }

  .library-link .btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }

  .verdicts {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .verdict-count {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 8px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-full);
    background: transparent;
    color: var(--text-color);
    cursor: pointer;
    font-size: 0.85em;
  }

  .verdict-count:hover {
    border-color: var(--accent-color);
  }

  .verdict-count.ok { color: var(--success-color); }
  .verdict-count.warning { color: var(--warning-color); }
  .verdict-count.error,
  .verdict-count.failed { color: var(--error-color); }

  .mib-empty-text {
    color: var(--text-dimmed);
    margin-top: 5px;
    display: block;
    text-align: center;
  }

  .mib-actions {
    display: flex;
    gap: 8px;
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

  .btn-small:hover {
    background-color: var(--hover-overlay-medium);
    border-color: var(--accent-color);
  }

  .add-path-section {
    margin-top: 20px;
    padding: 15px;
    background-color: var(--hover-overlay);
    border-radius: 6px;
  }

  .add-path-section h4 {
    margin: 0 0 12px 0;
    font-size: 1em;
    color: var(--text-color);
  }

  .add-path-form {
    display: flex;
    gap: 10px;
  }

  .add-path-form input {
    flex-grow: 1;
  }

  .system-dirs {
    margin-top: 16px;
  }

  .system-dirs h5 {
    margin: 0 0 4px 0;
    font-size: 0.9em;
    color: var(--text-color);
  }

  .system-dir {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 0;
    border-top: 1px solid var(--border-color);
  }

  .reload-section {
    margin-top: 20px;
    padding: 15px;
    background-color: var(--favorites-subtle);
    border: 1px solid var(--favorites-subtle-strong);
    border-radius: 6px;
  }
</style>
