// What the update banner says of a copy a package manager owns.
//
// Go decides (pkg/updater, managed.go and apply_<os>.go): Scoop, Chocolatey,
// Homebrew, pacman, a downstream build's Channel (Flathub), or a copy in a
// system directory that nothing names. Such a copy is told about the release
// and offered nothing to install — replacing its files behind the manager's
// back leaves the manager's record naming a version that is no longer there.

// The managers' names as they write them: proper nouns, in no locale. Every
// manager Go names has one (tests/update.test.mjs); a Channel the updater does
// not know is shown as it was set.
export const managerNames = {
  scoop: 'Scoop',
  choco: 'Chocolatey',
  brew: 'Homebrew',
  pacman: 'pacman',
  flathub: 'Flathub',
};

/** The display name of a manager Go names. */
export function managerName(id) {
  return managerNames[id] || id || '';
}

/**
 * The notice for a managed copy, from the update state: an i18n key, its
 * values, and the command to show beside it ('' for none). Null for a copy
 * the updater updates itself.
 */
export function managedNotice(state) {
  if (!state || !state.managed) return null;
  const manager = managerName(state.manager);
  const command = state.updateCommand || '';
  if (!manager) return { key: 'update.managed.system', values: {}, command: '' };
  if (command) return { key: 'update.managed.command', values: { manager }, command };
  if (state.updatePackage) {
    return { key: 'update.managed.package', values: { manager, package: state.updatePackage }, command: '' };
  }
  return { key: 'update.managed.named', values: { manager }, command: '' };
}
