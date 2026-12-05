/**
 * Open-scope statistics (pure functions): folds the assignments whitelist (scope key "gameId|env" -> function
 * list) into a per-function count of open environments.
 *
 * Semantics (consistent with the backend execution gate EnsureFunctionAssigned):
 * - total = the number of environments with a saved whitelist for this game (fetchAssignments filters by the
 *   scope headers, so the returned map only holds the current game's environment keys);
 * - open = how many of those environments opened this function (it appears in the whitelist); a function in
 *   no whitelist with total>0 is 0/total (not open);
 * - undefined input (a failed fetch) -> returns undefined, and the caller shows an unknown state;
 * - an empty table (this game never saved a whitelist) -> total=0, meaning "open by default".
 */
export type AssignmentScopeIndex = {
  /** The number of environments with a saved whitelist */
  total: number;
  /** Function ID -> the number of environments where the function is open */
  openByFunction: Map<string, number>;
};

export function computeAssignmentScopes(
  assignments: Record<string, string[]> | undefined,
): AssignmentScopeIndex | undefined {
  if (!assignments) return undefined;
  const keys = Object.keys(assignments);
  const openByFunction = new Map<string, number>();
  for (const functions of Object.values(assignments)) {
    if (!Array.isArray(functions)) continue;
    for (const fnId of functions) {
      if (!fnId) continue;
      openByFunction.set(fnId, (openByFunction.get(fnId) || 0) + 1);
    }
  }
  return { total: keys.length, openByFunction };
}
