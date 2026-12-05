/**
 * Humanizes field keys: camelCase/snake_case/kebab-case/dot paths -> space
 * separation + capitalized first letter. Used as the form label fallback
 * when a schema title is missing (todo.md F5).
 */
export function humanizeFieldKey(key: string): string {
  const words = key
    .replace(/[_\-.]+/g, ' ')
    .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
    .split(/\s+/)
    .filter(Boolean)
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1));
  return words.join(' ') || key;
}
