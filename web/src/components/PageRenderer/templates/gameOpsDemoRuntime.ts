/**
 * gameOpsDemoRuntime - the shared in-process demo data source for template previews
 *
 * Every game-ops business template reads the same in-memory instance, keeping the cross-page
 * linkage of players/tasks/bans/orders/campaigns consistent; the reset button calls resetGameOpsDemoRuntime to restore the initial seed.
 */

import type { PageExecuteFn } from '@/types/dashboard';
import { createGameOpsDemoStore, type GameOpsDemoStore } from './gameOpsDemoData';

export const gameOpsDemoRuntimeStore = createGameOpsDemoStore();

export function resetGameOpsDemoRuntime(): void {
  gameOpsDemoRuntimeStore.reset();
}

export function createGameOpsDemoExecutor(
  createExecutor: (store: GameOpsDemoStore) => PageExecuteFn,
): PageExecuteFn {
  return createExecutor(gameOpsDemoRuntimeStore);
}
