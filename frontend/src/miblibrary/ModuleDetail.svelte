<script>
  import { _ } from 'svelte-i18n';
  import { get } from 'svelte/store';
  import Icon from '../Icon.svelte';
  import MibDiagnosis from '../mib/MibDiagnosis.svelte';
  import { mibSources } from '../stores/mibSources';
  import { notificationStore } from '../stores/notifications';
  import { STATE_ICONS, inTree, actionsFor, smiDate, missingEntry, normaliseFolder, isLong } from '../utils/mibLibrary';
  import { ICONS as VERDICT_ICONS } from '../utils/mibVerdict';
  import { symbolsWanted } from '../utils/mibDependencies';
  import { treeFrom, flattenTree, MISSING as GRAPH_MISSING, NOT_LOADED as GRAPH_NOT_LOADED } from '../utils/mibGraph';
  import { OpenFolder, MibModuleInfo, MibDiagnose, MibDependencyGraph } from '../../wailsjs/go/app/App';

  // One module of the Library (design/mib-library.md): its state and its
  // file, what a loaded module says of itself, what it imports and what
  // imports it, the sources that hold it — MibModuleInfo, asked again after
  // every load — and what can be done to it, which the Library does.

  /** The module shown. */
  export let module = '';
  /** Its row in the list, when the list shows it. */
  export let row = null;
  /** Raised by the Library after every load. */
  export let generation = 0;
  export let mibFolder = '';
  /** Where each file of the MIB folder came from (ListMibOrigins), by file name. */
  export let origins = {};
  /** dependencyRoll of the last load. */
  export let roll = { missing: [] };
  /** A load is running: nothing is switched meanwhile. */
  export let busy = false;
  export let onSelect = () => {};
  export let onSwitch = async () => {};
  export let onEditor = async () => {};
  export let onTree = () => {};
  export let onExport = async () => {};

  let info = null;
  let failure = '';
  let token = 0;

  let diagnosis = null;
  let diagnosing = false;
  let descriptionOpen = false;
  let revisionsOpen = false;

  async function describe(m) {
    const mine = ++token;
    diagnosis = null;
    if (!m) {
      info = null;
      return;
    }
    try {
      const answer = await MibModuleInfo(m, get(mibSources));
      if (mine !== token) return;
      info = answer;
      failure = '';
    } catch (e) {
      if (mine !== token) return;
      info = null;
      failure = String(e?.message || e);
    }
  }
  $: describe(module, generation);

  let shownFor = '';
  $: if (module !== shownFor) {
    shownFor = module;
    descriptionOpen = false;
    revisionsOpen = false;
  }

  // The description's row while it answers for this module, else the list's.
  $: shown = info?.row?.module === module ? info.row : row;
  $: current = info?.row?.module === module ? info : null;
  $: identity = current?.identity || null;
  $: acts = actionsFor(shown ? [shown] : []);
  $: wanted = missingEntry(roll, module);
  $: addedFolder = !!shown?.folder && normaliseFolder(shown.folder) !== normaliseFolder(mibFolder);
  $: origin = shown?.file && !addedFolder ? origins[shown.file] || null : null;
  $: revisions = identity?.revisions || [];

  async function diagnose(file) {
    const mine = token;
    diagnosing = true;
    try {
      const d = await MibDiagnose(file);
      if (mine === token) diagnosis = d;
    } catch (e) {
      if (mine === token) diagnosis = { stage: '', summary: String(e?.message || e), fileName: file };
    } finally {
      diagnosing = false;
    }
  }

  async function openFolder(path) {
    try {
      await OpenFolder(path);
    } catch (e) {
      notificationStore.add(String(e?.message || e), 'error');
    }
  }

  // The dependency tree, read once per load and only when it is opened: the
  // graph reads the head of every file of the library.
  let treeOpen = false;
  let graph = null;
  let graphFor = -1;

  async function ensureGraph(gen) {
    if (graphFor === gen) return;
    graphFor = gen;
    try {
      graph = (await MibDependencyGraph()) || [];
    } catch (e) {
      graph = [];
    }
  }
  $: if (treeOpen) ensureGraph(generation);
  $: treeRows = treeOpen && graph ? flattenTree(treeFrom(graph, module)).slice(1) : [];
</script>

<div class="detail">
  {#if !shown}
    {#if failure}
      <p class="failure">{$_('mibLibrary.infoFailed', { values: { module, error: failure } })}</p>
    {:else}
      <p class="hint">{$_('common.loading')}</p>
    {/if}
  {:else}
    <header>
      <span class="state-icon state-{shown.state}"><Icon name={STATE_ICONS[shown.state]} size={18} /></span>
      <h3>{shown.module}</h3>
      <span class="state-label state-{shown.state}">{$_('mibLibrary.state.' + shown.state)}</span>
    </header>
    <p class="hint">{$_('mibLibrary.stateHint.' + shown.state)}</p>

    <div class="actions">
      {#if acts.switchOff.length}
        <button class="btn btn-small secondary" disabled={busy} on:click={() => onSwitch(acts.switchOff, false)}>
          <Icon name="eye-off" size={13} /> {$_('mibLibrary.switchOff')}
        </button>
      {/if}
      {#if acts.switchOn.length}
        <button class="btn btn-small" disabled={busy} on:click={() => onSwitch(acts.switchOn, true)}>
          <Icon name="eye" size={13} /> {$_('mibLibrary.switchOn')}
        </button>
      {/if}
      {#if shown.file}
        <button class="btn btn-small secondary" on:click={() => onEditor(shown)}>
          <Icon name="pencil" size={13} /> {$_('mibLibrary.openInEditor')}
        </button>
      {/if}
      {#if inTree(shown)}
        <button class="btn btn-small secondary" on:click={() => onTree(shown)}>
          <Icon name="list-filter" size={13} /> {$_('mibLibrary.showInTree')}
        </button>
      {/if}
      {#if shown.file}
        <button class="btn btn-small secondary" disabled={diagnosing} on:click={() => diagnose(shown.file)}>
          <Icon name="bug" size={13} /> {diagnosing ? $_('mibLibrary.diagnosing') : $_('mibLibrary.diagnose')}
        </button>
        <button class="btn btn-small secondary" on:click={() => onExport([shown])}>
          <Icon name="download" size={13} /> {$_('mibLibrary.exportDeps')}
        </button>
      {/if}
    </div>

    {#if diagnosis}
      <MibDiagnosis {diagnosis} fileName={shown.file} />
    {/if}

    <dl class="facts">
      {#if shown.file}
        <dt>{$_('mibLibrary.file')}</dt>
        <dd>
          <span class="mono">{shown.file}</span>
          {#if addedFolder}<span class="badge">{$_('mibLibrary.addedFolder')}</span>{/if}
          {#if shown.folder}
            <button class="link" title={shown.folder} on:click={() => openFolder(shown.folder)}>
              <Icon name="folder-open" size={13} /> {$_('mibLibrary.openFolder')}
            </button>
          {/if}
          {#if origin}
            <div class="sub">{$_('mibLibrary.origin', { values: { source: origin.sourceName, path: origin.path } })}</div>
          {/if}
          {#if shown.others?.length}
            <div class="sub">{$_('mibLibrary.others', { values: { files: shown.others.join(', ') } })}</div>
          {/if}
        </dd>
      {/if}

      {#if shown.verdict}
        <dt>{$_('mibLibrary.verdict')}</dt>
        <dd class="verdict {shown.verdict.level}">
          <Icon name={VERDICT_ICONS[shown.verdict.level]} size={14} />
          {$_('mibVerdict.' + shown.verdict.level, { values: { count: shown.verdict.count } })}
          {#if shown.verdict.detail}<div class="sub">{shown.verdict.detail}</div>{/if}
        </dd>
      {/if}

      {#if shown.root}
        <dt>{$_('mibLibrary.root')}</dt>
        <dd class="mono">{shown.root}</dd>
      {/if}
      {#if shown.vendor}
        <dt>{$_('mibLibrary.vendor')}</dt>
        <dd>{shown.vendor}</dd>
      {/if}

      {#if identity}
        {#if identity.organization}
          <dt>{$_('mibLibrary.organization')}</dt>
          <dd class="text">{identity.organization}</dd>
        {/if}
        {#if identity.lastUpdated}
          <dt>{$_('mibLibrary.lastUpdated')}</dt>
          <dd>{smiDate(identity.lastUpdated)}</dd>
        {/if}
        <dt>{$_('mibLibrary.contents')}</dt>
        <dd>
          {identity.language}
          · {$_('mibLibrary.objects', { values: { count: identity.objects } })}
          · {$_('mibLibrary.tables', { values: { count: identity.tables } })}
          · {$_('mibLibrary.notifications', { values: { count: identity.notifications } })}
          · {$_('mibLibrary.types', { values: { count: identity.types } })}
        </dd>
        {#if identity.contactInfo}
          <dt>{$_('mibLibrary.contact')}</dt>
          <dd class="text">{identity.contactInfo}</dd>
        {/if}
      {/if}
    </dl>

    {#if wanted}
      <section>
        <h4>{$_('mibLibrary.wantedBy')}</h4>
        <p class="mono">{wanted.neededBy.map((n) => n.file).join(', ')}</p>
        {#if symbolsWanted(wanted).length}
          <p class="sub">{$_('mibLibrary.wantedSymbols', { values: { symbols: symbolsWanted(wanted).join(', ') } })}</p>
        {/if}
        {#if wanted.cause}<p class="sub">{wanted.cause}</p>{/if}
      </section>
    {/if}

    {#if identity?.description}
      <section>
        <h4>{$_('mibLibrary.description')}</h4>
        <p class="text" class:clamped={!descriptionOpen && isLong(identity.description)}>{identity.description}</p>
        {#if isLong(identity.description)}
          <button class="link fold" on:click={() => (descriptionOpen = !descriptionOpen)}>
            {descriptionOpen ? $_('mibLibrary.less') : $_('mibLibrary.moreText')}
          </button>
        {/if}
      </section>
    {/if}

    {#if revisions.length}
      <section>
        <h4>{$_('mibLibrary.revisions')}</h4>
        <ul class="revisions">
          {#each revisionsOpen ? revisions : revisions.slice(0, 3) as rev, i (i)}
            <li><span class="mono">{smiDate(rev.date)}</span> <span class="text">{rev.description}</span></li>
          {/each}
        </ul>
        {#if revisions.length > 3}
          <button class="link fold" on:click={() => (revisionsOpen = !revisionsOpen)}>
            {revisionsOpen ? $_('mibLibrary.less') : $_('mibLibrary.allRevisions', { values: { count: revisions.length } })}
          </button>
        {/if}
      </section>
    {/if}

    {#if current}
      <section>
        <h4>{$_('mibLibrary.imports')}</h4>
        {#if current.imports?.length}
          <div class="chips">
            {#each current.imports as m (m)}
              <button class="chip" on:click={() => onSelect(m)}>{m}</button>
            {/each}
          </div>
        {:else}
          <p class="sub">{$_('mibLibrary.importsNone')}</p>
        {/if}
      </section>

      <section>
        <h4>{$_('mibLibrary.importedBy')}</h4>
        {#if current.importedBy?.length}
          <div class="chips">
            {#each current.importedBy as m (m)}
              <button class="chip" on:click={() => onSelect(m)}>{m}</button>
            {/each}
          </div>
        {:else}
          <p class="sub">{$_('mibLibrary.importedByNone')}</p>
        {/if}
      </section>
    {/if}

    {#if current?.imports?.length}
      <details bind:open={treeOpen}>
        <summary>{$_('mibLibrary.depTree')}</summary>
        {#if !graph}
          <p class="hint">{$_('common.loading')}</p>
        {:else}
          <ul class="tree">
            {#each treeRows as item, i (item.module + ':' + i)}
              <li style="padding-left:{(item.depth - 1) * 1.1}rem">
                <button class="link" on:click={() => onSelect(item.module)}>{item.module}</button>
                {#if item.status === GRAPH_MISSING}
                  <span class="tag missing">{$_('mibLibrary.depMissing')}</span>
                {:else if item.status === GRAPH_NOT_LOADED}
                  <span class="tag">{$_('mibLibrary.depNotLoaded')}</span>
                {/if}
                {#if item.cycle}
                  <span class="tag missing">{$_('mibLibrary.depCycle')}</span>
                {:else if item.repeated}
                  <span class="tag">{$_('mibLibrary.depRepeated')}</span>
                {/if}
              </li>
            {/each}
          </ul>
        {/if}
      </details>
    {/if}

    {#if shown.copies?.length}
      <section>
        <h4>{$_('mibLibrary.copies')}</h4>
        <ul class="copies">
          {#each shown.copies as c (c.source + ':' + c.path)}
            <li>
              <strong>{c.sourceName}</strong> <span class="mono sub">{c.path}</span>
              {#if c.errors > 0}<span class="tag missing">{$_('mibLibrary.copyErrors', { values: { count: c.errors } })}</span>{/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}
  {/if}
</div>

<style>
  .detail {
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
    padding: 12px 14px;
  }

  header {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  h3 {
    margin: 0;
    font-size: 1.15em;
    word-break: break-all;
  }

  h4 {
    margin: 0 0 4px;
    font-size: 0.85em;
    font-weight: 600;
    color: var(--text-muted);
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }

  p {
    margin: 0;
  }

  .hint,
  .sub {
    color: var(--text-muted);
    font-size: 0.85em;
  }

  .failure {
    color: var(--error-color);
  }

  .state-icon {
    display: inline-flex;
  }

  .state-label {
    font-size: 0.85em;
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

  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .facts {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 4px 14px;
    margin: 0;
    font-size: 0.9em;
  }

  dt {
    color: var(--text-muted);
  }

  dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .mono {
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 0.95em;
  }

  .text {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }

  .clamped {
    display: -webkit-box;
    -webkit-line-clamp: 6;
    line-clamp: 6;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .verdict {
    display: block;
  }

  .verdict.failed {
    color: var(--error-color);
  }

  .verdict.error,
  .verdict.warning {
    color: var(--warning-color);
  }

  .verdict .sub {
    color: var(--text-muted);
  }

  .badge {
    margin-left: 6px;
    padding: 1px 6px;
    border-radius: var(--radius-sm);
    background-color: var(--accent-subtle);
    font-size: 0.8em;
  }

  .link {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    margin-left: 6px;
    padding: 0;
    border: none;
    background: none;
    color: var(--accent-color);
    cursor: pointer;
    font: inherit;
    font-size: 0.9em;
  }

  .link.fold {
    margin: 4px 0 0;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }

  .chip {
    padding: 2px 8px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-full);
    background: transparent;
    color: var(--text-color);
    cursor: pointer;
    font-size: 0.85em;
  }

  .chip:hover {
    border-color: var(--accent-color);
    color: var(--accent-color);
  }

  .revisions,
  .copies,
  .tree {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.9em;
  }

  .tree .link {
    margin-left: 0;
  }

  .tag {
    margin-left: 6px;
    padding: 0 6px;
    border-radius: var(--radius-sm);
    background-color: var(--bg-lighter-color);
    color: var(--text-muted);
    font-size: 0.8em;
  }

  .tag.missing {
    background-color: var(--warning-subtle);
    color: var(--warning-color);
  }

  details summary {
    cursor: pointer;
    font-size: 0.85em;
    font-weight: 600;
    color: var(--text-muted);
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }

  details[open] summary {
    margin-bottom: 4px;
  }
</style>
