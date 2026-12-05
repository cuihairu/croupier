/**
 * SUI-034: presentation merging for named display variants (the SUI-031 protocol).
 *
 * Protocol overlay semantics (docs/architecture/pagespec-protocol.md "named display variants"):
 * - jsonSchema and call-related items always come from the base: variants are pure presentation operations, and no variant changes
 *   the submitted structure, validation, or governance;
 * - page-level properties (layout/groups/submitButton/cancelButton): declaring them in a variant replaces the whole
 *   set; undeclared ones inherit from the base;
 * - fields merge by key: same-key entries are overridden per declared property (the variant wins); keys unique to the variant
 *   (which must resolve in jsonSchema, validated by SUI-033) are appended as presentation entries;
 * - no delete semantics (v1 has no null-to-delete): a variant cannot retract base overrides.
 *
 * Pure function, idempotent: reads its inputs only. Used by the SUI-034 editor per-style preview; SUI-035 (effective
 * default resolution) and SUI-036 (published form switching) reuse the same merge rules.
 */
import type { FormFieldSpec, FormPresentationSpec, FormVariantFieldSpec } from '@/types/dashboard';

/** Resolve the effective presentation of a named style: when variantKey is empty or no declared variant resolves, return the base
 *  presentation itself (consistent with the fallback in the protocol resolution chain). */
export function resolveVariantPresentation(
  base: FormPresentationSpec,
  variantKey?: string,
): FormPresentationSpec {
  if (!variantKey) return base;
  const variant = (base.variants || []).find((item) => item && item.key === variantKey);
  if (!variant) return base;

  const baseFields: FormFieldSpec[] = base.fields || [];
  const variantFields: FormVariantFieldSpec[] = variant.fields || [];
  const overrides = new Map<string, FormVariantFieldSpec>();
  for (const item of variantFields) {
    if (item && typeof item.key === 'string') overrides.set(item.key, item);
  }
  const mergedFields: FormFieldSpec[] = baseFields.map((field) => {
    const override = overrides.get(field.key);
    if (!override) return field;
    return { ...field, ...override } as FormFieldSpec;
  });
  const baseKeys = new Set(baseFields.map((field) => field.key));
  for (const item of variantFields) {
    if (item && typeof item.key === 'string' && !baseKeys.has(item.key)) {
      mergedFields.push({ ...item } as FormFieldSpec);
    }
  }

  return {
    ...base,
    layout: variant.layout || base.layout,
    groups: variant.groups ?? base.groups,
    fields: mergedFields,
    submitButton: variant.submitButton ?? base.submitButton,
    cancelButton: variant.cancelButton ?? base.cancelButton,
  };
}
