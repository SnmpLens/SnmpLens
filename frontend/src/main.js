import './style.css'
import './styles/shared.css'
import { setupI18n } from './i18n/index.js'
import { mount } from 'svelte'
import { EventsOn } from '../wailsjs/runtime/runtime'
import { StateLoad, StateSave, StateRemove, InterfaceBringOver, InterfaceHandedOver } from '../wailsjs/go/app/App'
import { loadState, flush, getItem, earlier } from './utils/persist.js'

// `new App({ target })` was the Svelte 3 and 4 way and Svelte 5 refuses it
// outright (`component_api_invalid_new`). A component is no longer a class, so
// there is nothing to construct; `mount` is the replacement and this is the only
// call site in the app.
//
// setupI18n() must still resolve BEFORE this runs. svelte-i18n throws on a
// `$_(...)` evaluated before a locale is loaded, and App.svelte reads one in its
// first render — so mounting early does not show untranslated text, it shows
// nothing at all.
//
// The interface's documents are read from Go before either (utils/persist.js),
// and the application is IMPORTED after that, not merely mounted: the stores
// read their documents when their modules are evaluated, which a static import
// would do before anything here ran.
//
// A start after an update from 1.11 or earlier opens this window hidden, only
// for what that version kept in localStorage to reach Go, since the native
// window cannot read it (app.HandOverDue): once it has, with the settings key
// a version before 1.5 kept there too, Go starts the native window instead and
// this one goes no further.
//
// Where that window could not open at that start, the native one was used and
// wrote documents of its own: what this one kept is laid under them, once
// (InterfaceBringOver, which does nothing at any other start).
const go = { load: StateLoad, save: StateSave, remove: StateRemove }
loadState(go)
  .then(handOver)
  .then((leaving) => {
    if (leaving) return
    return setupI18n()
      .then(() => import('./App.svelte'))
      .then(({ default: App }) => {
        mount(App, {
          target: document.getElementById('app')
        })
      })
  })

/** @param {boolean} read whether Go's documents were read */
async function handOver(read) {
  try {
    if (read) {
      await flush()
      const { handOverLegacyKey } = await import('./utils/crypto.js')
      const before = earlier()
      await handOverLegacyKey(before.settings ?? getItem('settings'))
      if (await InterfaceBringOver(before)) await loadState(go)
    }
    return await InterfaceHandedOver(read)
  } catch (e) {
    console.warn('the documents could not be handed over; staying in this window:', e)
    return false
  }
}

// The window moved to another supervision — the system service's, or its own
// once the service stopped. Every store read from the one before, so the
// interface starts again and reads everything afresh from the one it drives now.
EventsOn('backend:changed', () => window.location.reload())
