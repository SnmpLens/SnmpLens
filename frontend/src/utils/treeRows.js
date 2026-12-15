// The rows the MIB tree shows, and which node each one names.
//
// In the compact view a chain of single children is ONE row, drawn as the
// path it folds ("iso › org › dod › internet"), and that row names the LAST
// node of the chain: the one whose children are listed under it, and the one
// a click, the keyboard, the context menu and a double click act on. The row
// used to choose the FIRST node of the chain, which is not the one it names —
// a GET from it asked for `iso` — and the arrows walked through the nodes of
// the chain one by one, each highlighting the same row. The native window
// (internal/native/mibtree.go) chooses the last node too.

/** The nodes a row starting at `node` folds, itself first. */
export function chainOf(node, compact) {
  const path = [node];
  if (!compact) return path;
  let current = node;
  while (current.children && current.children.length === 1) {
    current = current.children[0];
    path.push(current);
  }
  return path;
}

/**
 * The rows on screen, top to bottom: `start` carries the row's unfolded state
 * (the tree draws its children when `start.expanded`), `end` is the node it
 * names and lists the children of, `path` every node it stands for.
 */
export function visibleRows(nodes, compact) {
  const rows = [];
  const walk = (list) => {
    for (const node of list || []) {
      const path = chainOf(node, compact);
      const end = path[path.length - 1];
      rows.push({ start: node, end, path });
      if (node.expanded && end.children && end.children.length > 0) {
        walk(end.children);
      }
    }
  };
  walk(nodes);
  return rows;
}

/** The index of the row standing for `node`, -1 for none. */
export function rowOf(rows, node) {
  if (!node) return -1;
  return rows.findIndex((r) => r.path.some((n) => n.oid === node.oid));
}

/** Unfolds a row: in the compact view, every node of its chain. */
export function unfold(row) {
  for (const n of row.path) n.expanded = true;
}
