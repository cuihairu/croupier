import type { PageNode } from './model';

/**
 * The constant (import) shared model and parsing: the constant form's options come from game config
 * tables; import once, store as a component template, then drag-select it from the composite page's
 * component library.
 */

export type FieldOption = { value: string; label?: string };

export type ConstantField = {
  /** The variable name (referenced by downstream refreshOn/parameters); editable per instance. */
  key: string;
  /** The display name (the dropdown label), equal to the constant name in the import config. */
  title: string;
  options: FieldOption[];
};

export type ImportMode = 'long' | 'wide';

/** schema JSON -> the constant field list (returns empty on parse failure). */
export function schemaToFields(value: string | undefined): ConstantField[] {
  if (!value || !value.trim()) return [];
  try {
    const obj = JSON.parse(value) as { properties?: Record<string, Record<string, unknown>> };
    const props = obj.properties ?? {};
    return Object.entries(props).map(([key, p]) => {
      const enumArr = Array.isArray(p.enum) ? (p.enum as unknown[]).map(String) : [];
      const namesArr = Array.isArray(p.enumNames) ? (p.enumNames as unknown[]).map(String) : [];
      return {
        key,
        title: typeof p.title === 'string' && p.title ? p.title : key,
        options: enumArr.map((v, i) => ({ value: v, label: namesArr[i] ?? v })),
      };
    });
  } catch {
    return [];
  }
}

/** The constant field list -> schema JSON (for the editor's two-way sync). */
export function fieldsToSchemaJson(fields: ConstantField[]): string {
  // Defensive hardening: skip empty keys; the first of duplicate keys wins (a later same-name silent collapse would lose values)
  const seen = new Set<string>();
  const properties = Object.fromEntries(
    fields
      .filter((f) => {
        const key = f.key.trim();
        if (!key || seen.has(key)) return false;
        seen.add(key);
        return true;
      })
      .map((f) => [
        f.key.trim(),
        {
          type: 'string',
          title: f.title,
          ...(f.options.length > 0
            ? {
                enum: f.options.map((o) => o.value),
                ...(f.options.some((o) => o.label && o.label !== o.value)
                  ? { enumNames: f.options.map((o) => o.label ?? o.value) }
                  : {}),
              }
            : {}),
        },
      ]),
  );
  return JSON.stringify({ type: 'object', properties }, null, 2);
}

/** Rows -> constant definitions: long tables aggregate by name; wide tables yield one constant per row. */
export function rowsToFields(rows: unknown[][], mode: ImportMode): ConstantField[] {
  const out: ConstantField[] = [];
  if (mode === 'long') {
    const byName = new Map<string, FieldOption[]>();
    const order: string[] = [];
    for (const row of rows) {
      const name = String(row[0] ?? '').trim();
      const value = String(row[1] ?? '').trim();
      if (!name || !value) continue;
      const label =
        row[2] !== undefined && String(row[2]).trim() !== '' ? String(row[2]).trim() : undefined;
      if (!byName.has(name)) {
        byName.set(name, []);
        order.push(name);
      }
      byName.get(name)!.push({ value, label });
    }
    for (const name of order) {
      out.push({ key: name, title: name, options: byName.get(name)! });
    }
    return out;
  }
  for (const row of rows) {
    const name = String(row[0] ?? '').trim();
    if (!name) continue;
    const options = row
      .slice(1)
      .map((v) => String(v ?? '').trim())
      .filter(Boolean)
      .map((v) => ({ value: v }));
    if (options.length === 0) continue;
    out.push({ key: name, title: name, options });
  }
  return out;
}

/** JSON -> the constant field list (an object {name:[options]} / an array [{name,options}] / a plain value array). */
export function jsonToFields(parsed: unknown): ConstantField[] {
  if (Array.isArray(parsed)) {
    const first = parsed[0];
    if (first !== null && typeof first === 'object') {
      return (parsed as Array<Record<string, unknown>>)
        .map((item) => {
          const name = String(item.name ?? '').trim();
          const options = Array.isArray(item.options)
            ? (item.options as unknown[]).map((v) =>
                typeof v === 'object' && v !== null
                  ? {
                      value: String((v as Record<string, unknown>).value ?? ''),
                      label: String((v as Record<string, unknown>).label ?? ''),
                    }
                  : { value: String(v) },
              )
            : [];
          return { key: name, title: name, options };
        })
        .filter((f) => f.key && f.options.length > 0);
    }
    return [
      {
        key: 'field1',
        title: 'field1',
        options: (parsed as unknown[]).map((v) => ({ value: String(v) })),
      },
    ];
  }
  if (parsed && typeof parsed === 'object') {
    return Object.entries(parsed as Record<string, unknown>)
      .filter(([, v]) => Array.isArray(v))
      .map(([name, opts]) => ({
        key: name,
        title: name,
        options: (opts as unknown[]).map((v) =>
          typeof v === 'object' && v !== null
            ? {
                value: String((v as Record<string, unknown>).value ?? ''),
                label: String((v as Record<string, unknown>).label ?? ''),
              }
            : { value: String(v) },
        ),
      }))
      .filter((f) => f.options.length > 0);
  }
  return [];
}

/** Builds the staticForm node from the constant fields (for import-to-template storage). */
export function staticFormNodeFromFields(
  fields: ConstantField[],
  title: string,
  span = 24,
): PageNode {
  return {
    id: `staticForm-${Date.now().toString(36)}`,
    type: 'staticForm',
    props: {
      title,
      span,
      staticSchema: fieldsToSchemaJson(fields),
    },
  };
}
