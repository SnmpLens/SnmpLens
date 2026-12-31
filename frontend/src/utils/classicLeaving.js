// What the classic window says of its own end, once each time it is opened: Go says
// whether this is that window (InterfaceGet), and a page that is loaded again, after a
// restore or when the supervision moves, is the same opening.

const SAID = 'snmplens_leaving_said';

/**
 * @param {{leaving?: boolean} | null} iface what InterfaceGet answered
 * @param {Pick<Storage, 'getItem' | 'setItem'>} session what lasts as long as the window
 * @returns {any} iface when there is something to say, null otherwise
 */
export function leavingToSay(iface, session) {
  if (!iface?.leaving) return null;
  try {
    if (session.getItem(SAID)) return null;
    session.setItem(SAID, '1');
  } catch {
    // Said again rather than never.
  }
  return iface;
}
