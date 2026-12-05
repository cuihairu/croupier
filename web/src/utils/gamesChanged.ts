/**
 * Game profile change broadcast: dispatches games:changed after a game is
 * added/edited; GameSelector listens for it and refetches the authorized
 * list immediately so the change is visible at once.
 */
export const GAMES_CHANGED_EVENT = 'games:changed';

export function notifyGamesChanged(): void {
  if (typeof window === 'undefined') return;
  window.dispatchEvent(new Event(GAMES_CHANGED_EVENT));
}
