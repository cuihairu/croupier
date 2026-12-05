import { localizedText } from '@/utils/localizedText';
import type { ComponentTemplateUsage } from '@/types/dashboard';
import type { ComponentTemplateDTO } from './ComponentLibrary';

/**
 * Template freshness comparison (U11 update reminder): compares the page
 * snapshot (key+digest, submitted with each save) against the current
 * template catalog list and produces the display-name list of "updated"
 * templates.
 *
 * Gates (missing one means NOT stale, to avoid false positives):
 * - stale only when both sides have a digest and they differ (old snapshots
 *   or unmigrated templates without a digest are undecidable, skip);
 * - a deleted template (absent from the current list) is not stale --
 *   deletion is not "a new version exists".
 */
export function computeStaleTemplateNames(
  usage: ComponentTemplateUsage[],
  items: ComponentTemplateDTO[],
): string[] {
  const byKey = new Map(items.map((t) => [t.key, t]));
  const stale: string[] = [];
  for (const u of usage) {
    const cur = byKey.get(u.key);
    if (cur && u.digest && cur.digest && u.digest !== cur.digest) {
      stale.push(localizedText(cur.name, 'zh-CN', cur.key));
    }
  }
  return stale;
}
