/**
 * Option construction and filtering for the user-form role dropdown (OPEN-ISSUES #19).
 *
 * The backend roles table carries a short Chinese description (seeded by roles.json); the dropdown used
 * to render only English role codes (incomprehensible). The description goes on a secondary line of the
 * dropdown row: the selected tag keeps the role name (avoids an over-long tag); search matches both.
 */

/** Role dropdown options (label = the role name used by the selected tag; description goes to the optionRender secondary line). */
export interface RoleSelectOption {
  value: string;
  label: string;
  description: string;
}

export function buildRoleOptions(
  roles: ReadonlyArray<{ name: string; description?: string }>,
): RoleSelectOption[] {
  return roles.map((r) => ({
    value: r.name,
    label: r.name,
    description: (r.description ?? '').trim(),
  }));
}

/** Dropdown search filter: a role is kept when either its name or description matches (case-insensitive). */
export function roleOptionFilter(input: string, option?: unknown): boolean {
  const q = input.trim().toLowerCase();
  if (!q) return true;
  // antd BaseOptionType is an index-signature shape with untyped values; narrow by the known keys
  const o = (option ?? {}) as { value?: unknown; description?: unknown };
  const value = String(o.value ?? '').toLowerCase();
  const description = String(o.description ?? '').toLowerCase();
  return value.includes(q) || description.includes(q);
}
