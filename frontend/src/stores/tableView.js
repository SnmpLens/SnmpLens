import { writable } from 'svelte/store';
import * as persist from '../utils/persist.js';

// Whether the Operations tab draws a MIB table transposed: one row per column
// of the table and one column per entry. A table with forty columns and three
// entries reads across the screen otherwise. Remembered, like the MIB tab's
// view, and a store rather than the results' own state because the shell
// destroys a tab's components on every switch.

export const TABLE_TRANSPOSED_KEY = 'snmplens_table_transposed';

export const tableTransposed = writable((() => {
  try {
    return persist.getItem(TABLE_TRANSPOSED_KEY) === 'true';
  } catch (e) {
    return false;
  }
})());

tableTransposed.subscribe((on) => {
  try {
    persist.setItem(TABLE_TRANSPOSED_KEY, on ? 'true' : 'false');
  } catch (e) {
    /* kept for this session only */
  }
});
