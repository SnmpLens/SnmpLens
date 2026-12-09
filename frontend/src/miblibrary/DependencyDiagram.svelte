<script>
  import { _ } from 'svelte-i18n';
  import Icon from '../Icon.svelte';
  import Dialog from '../mibeditor/Dialog.svelte';
  import DependencyDiagram from './DependencyDiagram.svelte';
  import { diagramOf, neighbourhood } from '../utils/mibDiagram';

  // A module's dependencies as a diagram (utils/mibDiagram.js lays it out):
  // what imports it above, what it imports below, layer after layer, an arrow
  // per IMPORTS. An import another path already reaches is drawn while one of
  // its ends is pointed at, or always with "every import". A hover lights a
  // module's arrows; a click shows that module, as on the Library's list.

  /** MibDependencyGraph's answer; null while it is read. */
  export let graph = null;
  export let module = '';
  /** The module's imports, when the graph does not know it (a module of the index). */
  export let rootImports = null;
  /** The module's state when the graph has no word for it: 'index'. */
  export let rootStatus = '';
  export let onSelect = () => {};
  /** Drawn in the dialog, with room for more. */
  export let enlarged = false;

  // Marker ids are document-wide: the diagram and its enlarged copy are both
  // in the page while the dialog is open.
  const instance = Math.random().toString(36).slice(2, 8);

  let hovered = '';
  let big = false;
  let every = false;

  $: diagram = diagramOf(graph, module, {
    rootImports,
    rootStatus,
    every,
    maxImporters: enlarged ? 24 : 8,
    maxNodes: enlarged ? 150 : 60,
  });
  $: lit = neighbourhood(diagram, hovered);
  $: if (module) hovered = '';
  $: cycles = diagram.edges.some((e) => e.back);
  $: indexed = diagram.nodes.some((n) => n.status === 'index');

  function onKey(event, target) {
    if (event.key !== 'Enter' && event.key !== ' ') return;
    event.preventDefault();
    onSelect(target);
  }
</script>

{#if graph === null}
  <p class="hint">{$_('common.loading')}</p>
{:else}
  <div class="bar">
    <span class="hint">
      {$_('mibLibrary.diagram.summary', { values: { needs: diagram.needs, importers: diagram.importers } })}
    </span>
    <span class="tools">
      {#if diagram.implied || every}
        <label class="every">
          <input type="checkbox" bind:checked={every} /> {$_('mibLibrary.diagram.every')}
        </label>
      {/if}
      {#if !enlarged}
        <button class="link" on:click={() => (big = true)}>
          <Icon name="maximize-2" size={13} /> {$_('mibLibrary.diagram.enlarge')}
        </button>
      {/if}
    </span>
  </div>

  <p class="hint">{$_('mibLibrary.diagram.hint')}</p>

  <div class="canvas" class:enlarged>
    <svg width={diagram.width} height={diagram.height} viewBox="0 0 {diagram.width} {diagram.height}"
      role="group" aria-label={$_('mibLibrary.diagram.title', { values: { module } })}>
      <defs>
        <marker id="arrow-{instance}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">
          <path class="arrow" d="M0,0 L10,5 L0,10 z" />
        </marker>
        <marker id="arrow-lit-{instance}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">
          <path class="arrow lit" d="M0,0 L10,5 L0,10 z" />
        </marker>
        <marker id="arrow-back-{instance}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">
          <path class="arrow back" d="M0,0 L10,5 L0,10 z" />
        </marker>
      </defs>

      {#each diagram.edges as e, i (e.from + '>' + e.to)}
        {#if !e.implied || lit.edges.has(i)}
          <path class="edge" class:back={e.back} class:lit={lit.edges.has(i)} class:dim={!!hovered && !lit.edges.has(i)}
            d={e.path}
            marker-end="url(#arrow{e.back ? '-back' : lit.edges.has(i) ? '-lit' : ''}-{instance})" />
        {/if}
      {/each}

      {#each diagram.nodes as n (n.id)}
        {#if n.more}
          <g class="node more" transform="translate({n.x},{n.y})">
            <text x={n.w / 2} y={n.h / 2} text-anchor="middle" dominant-baseline="central">
              {$_('mibLibrary.diagram.more', { values: { count: n.more } })}
            </text>
          </g>
        {:else}
          <g class="node status-{n.status}" class:root={n.root} class:dim={!!hovered && !lit.nodes.has(n.id)}
            transform="translate({n.x},{n.y})" role="button" tabindex="0" aria-label={n.module}
            on:click={() => onSelect(n.module)}
            on:keydown={(event) => onKey(event, n.module)}
            on:mouseenter={() => (hovered = n.id)}
            on:mouseleave={() => (hovered = '')}
            on:focus={() => (hovered = n.id)}
            on:blur={() => (hovered = '')}>
            <title>{n.module}</title>
            <rect width={n.w} height={n.h} rx="6" />
            <circle cx="13" cy={n.h / 2} r="4" />
            <text x="24" y={n.h / 2} dominant-baseline="central">{n.label}</text>
          </g>
        {/if}
      {/each}
    </svg>
  </div>

  <ul class="legend">
    <li><span class="swatch status-loaded"></span>{$_('mibLibrary.diagram.legend.loaded')}</li>
    <li><span class="swatch status-notloaded"></span>{$_('mibLibrary.diagram.legend.notloaded')}</li>
    <li><span class="swatch status-missing"></span>{$_('mibLibrary.diagram.legend.missing')}</li>
    <li><span class="swatch status-builtin"></span>{$_('mibLibrary.diagram.legend.builtin')}</li>
    {#if indexed}
      <li><span class="swatch status-index"></span>{$_('mibLibrary.state.index')}</li>
    {/if}
    {#if cycles}
      <li><span class="stroke back"></span>{$_('mibLibrary.diagram.legend.cycle')}</li>
    {/if}
    <li><span class="stroke"></span>{$_('mibLibrary.diagram.legend.arrow')}</li>
  </ul>
  {#if diagram.hidden}
    <p class="hint">{$_('mibLibrary.diagram.hidden', { values: { count: diagram.hidden } })}</p>
  {/if}
{/if}

{#if big}
  <Dialog title={$_('mibLibrary.diagram.title', { values: { module } })} icon="workflow" width={1600} on:close={() => (big = false)}>
    <DependencyDiagram {graph} {module} {rootImports} {rootStatus} {onSelect} enlarged />
  </Dialog>
{/if}

<style>
  .bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 6px;
  }

  .hint {
    margin: 0 0 6px;
    color: var(--text-muted);
    font-size: 0.85em;
  }

  .link {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
    padding: 0;
    border: none;
    background: none;
    color: var(--accent-color);
    cursor: pointer;
    font: inherit;
    font-size: 0.85em;
  }

  .tools {
    display: inline-flex;
    align-items: center;
    gap: 14px;
    flex-shrink: 0;
  }

  .every {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--text-muted);
    font-size: 0.85em;
    cursor: pointer;
  }

  .canvas {
    overflow: auto;
    max-height: 560px;
    border: 1px solid var(--border-color);
    border-radius: var(--radius-md);
    background-color: var(--bg-color);
  }

  .canvas.enlarged {
    max-height: none;
  }

  svg {
    display: block;
    margin: 0 auto;
  }

  .edge {
    fill: none;
    stroke: var(--text-muted);
    stroke-opacity: 0.55;
    stroke-width: 1.3;
    transition: stroke-opacity 0.12s;
  }

  .edge.lit {
    stroke: var(--accent-color);
    stroke-opacity: 1;
    stroke-width: 2;
  }

  .edge.back {
    stroke: var(--error-color);
    stroke-opacity: 0.9;
    stroke-dasharray: 5 4;
  }

  .edge.dim {
    stroke-opacity: 0.12;
  }

  .arrow {
    fill: var(--text-muted);
  }

  .arrow.lit {
    fill: var(--accent-color);
  }

  .arrow.back {
    fill: var(--error-color);
  }

  .node {
    cursor: pointer;
    transition: opacity 0.12s;
  }

  .node:focus {
    outline: none;
  }

  .node rect {
    fill: var(--bg-light-color);
    stroke: var(--border-color);
    stroke-width: 1.2;
  }

  .node:hover rect,
  .node:focus-visible rect {
    stroke: var(--accent-color);
    stroke-width: 2;
  }

  .node text {
    fill: var(--text-color);
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 11px;
  }

  .node circle {
    fill: var(--text-muted);
  }

  .node.dim {
    opacity: 0.35;
  }

  .node.root rect {
    fill: var(--accent-subtle-medium);
    stroke: var(--accent-color);
    stroke-width: 2;
  }

  .node.root text {
    font-weight: 700;
  }

  .node.more {
    cursor: default;
  }

  .node.more text {
    fill: var(--text-muted);
    font-style: italic;
  }

  .status-loaded circle {
    fill: var(--success-color);
  }

  .status-notloaded rect {
    stroke-dasharray: 4 3;
  }

  .status-notloaded text,
  .status-builtin text {
    fill: var(--text-muted);
  }

  .status-missing rect {
    fill: var(--warning-subtle);
    stroke: var(--warning-color);
    stroke-dasharray: 4 3;
  }

  .status-missing circle {
    fill: var(--warning-color);
  }

  .status-builtin circle {
    fill: var(--text-dimmed);
  }

  .status-index rect {
    stroke: var(--accent-color);
    stroke-dasharray: 4 3;
  }

  .status-index circle {
    fill: var(--accent-color);
  }

  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    margin: 6px 0 0;
    padding: 0;
    list-style: none;
    color: var(--text-muted);
    font-size: 0.8em;
  }

  .legend li {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }

  .swatch {
    width: 14px;
    height: 10px;
    border: 1.5px solid var(--border-color);
    border-radius: 3px;
    background-color: var(--bg-light-color);
  }

  .swatch.status-loaded {
    border-color: var(--success-color);
  }

  .swatch.status-notloaded {
    border-style: dashed;
    border-color: var(--text-muted);
  }

  .swatch.status-missing {
    border-style: dashed;
    border-color: var(--warning-color);
    background-color: var(--warning-subtle);
  }

  .swatch.status-builtin {
    border-color: var(--text-dimmed);
  }

  .swatch.status-index {
    border-style: dashed;
    border-color: var(--accent-color);
  }

  .stroke {
    width: 18px;
    height: 0;
    border-top: 1.5px solid var(--text-muted);
  }

  .stroke.back {
    border-top: 1.5px dashed var(--error-color);
  }
</style>
