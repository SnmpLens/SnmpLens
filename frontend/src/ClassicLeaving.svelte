<script>
  import { onMount } from 'svelte';
  import { get } from 'svelte/store';
  import { _ } from 'svelte-i18n';
  import { InterfaceGet, InterfaceSet, InterfaceRestart, OpenURL } from '../wailsjs/go/app/App';
  import { notificationStore } from './stores/notifications';
  import { leavingToSay } from './utils/classicLeaving';
  import Icon from './Icon.svelte';

  // The update after this version removes this window. It says so each time it is
  // opened, with the way to the other one and the way to say what keeps somebody here.
  let iface = null;
  let busy = false;
  let dialog;

  onMount(async () => {
    try {
      iface = leavingToSay(await InterfaceGet(), sessionStorage);
    } catch (e) {
      console.warn('InterfaceGet failed:', e);
    }
  });

  // A screen reader reads a dialog out when the focus enters it.
  $: if (dialog) dialog.focus();

  const stay = () => (iface = null);

  async function openTheOther() {
    busy = true;
    try {
      await InterfaceSet('native');
      await InterfaceRestart();
    } catch (e) {
      notificationStore.add(get(_)('settings.general.interfaceRestartFailed', { values: { error: String(e) } }), 'error');
      busy = false;
    }
  }

  // While it is open the keys are its own: the MIB tree takes Enter from whatever has the
  // focus, and pressed on a button here it did nothing.
  function onKey(event) {
    if (!iface) return;
    event.stopPropagation();
    if (event.key === 'Escape') stay();
  }

  function onFocus(event) {
    if (iface && dialog && !dialog.contains(event.target)) dialog.focus();
  }
</script>

<svelte:window on:keydown|capture={onKey} on:focusin={onFocus} />

{#if iface}
  <div class="leaving-overlay" role="presentation">
    <div class="leaving-dialog" role="dialog" aria-modal="true" aria-labelledby="leaving-title"
      aria-describedby="leaving-text" tabindex="-1" bind:this={dialog}>
      <h3 id="leaving-title"><Icon name="triangle-alert" class="icon-warning" size={18} /> {$_('classicLeaving.title')}</h3>
      <div id="leaving-text">
        <p>{$_('classicLeaving.body')}</p>
        <p class="more">{$_(iface.reader ? 'classicLeaving.reader' : 'classicLeaving.now')}</p>
      </div>
      <div class="leaving-actions">
        <button class="btn secondary" on:click={() => OpenURL(iface.report)}>
          <Icon name="message-square-warning" size={15} /> {$_('classicLeaving.report')}
        </button>
        <span class="apart"></span>
        <button class="btn secondary" disabled={busy} on:click={stay}>{$_('classicLeaving.stay')}</button>
        {#if !iface.reader}
          <button class="btn btn-primary" disabled={busy} on:click={openTheOther}>{$_('classicLeaving.open')}</button>
        {/if}
      </div>
    </div>
  </div>
{/if}

<style>
  .leaving-overlay {
    position: fixed;
    inset: 0;
    background-color: var(--backdrop-color-strong);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 1100;
  }

  .leaving-dialog {
    background-color: var(--bg-light-color);
    border: 1px solid var(--border-color);
    border-radius: 8px;
    box-shadow: 0 5px 20px var(--shadow-color-strong);
    padding: 22px;
    width: 90%;
    max-width: 580px;
    outline: none;
  }

  h3 {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0 0 14px;
    font-size: 1.1em;
    color: var(--text-color);
  }

  p {
    margin: 0 0 12px;
    color: var(--text-color);
    line-height: 1.5;
  }

  .more {
    margin-bottom: 22px;
    color: var(--text-light);
  }

  .leaving-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
  }

  .leaving-actions .btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .apart {
    flex: 1;
  }
</style>
