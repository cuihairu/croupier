import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Select, type SelectProps } from 'antd';
import { useScopeReload } from '@/hooks/useScopeReload';

/**
 * The unified wrapper for "searchable dropdown + server-side aggregated options" (the #21/#22/#23/#26/#33/#34 family).
 *
 * Background: these filters' options must come from the **server-side aggregate endpoint** (the full distinct set);
 * they cannot be derived from the current filtered list -- proven by #14: after picking one option the options collapse
 * to one. The option data is also scoped: switching game/environment in the top bar must refetch (the #38 audit
 * family). Hand-writing both in every page would inevitably drift, so they converge here:
 * - fetch once on mount; global scope changes refetch automatically (built into useScopeReload);
 * - a fetch failure silently keeps the previous options (the option endpoint is auxiliary; it never interrupts the form);
 * - options with a count render as `label (count)` (consistent with the aggregate endpoint's resource-count semantics);
 * - an `epoch` change forces a refetch (post-write refreshes such as "category counts changed after a semantic save").
 */

export type ServerSelectOptionInput = string | { value: string; label?: string; count?: number };

export interface ServerOptionsSelectProps extends Omit<SelectProps, 'options' | 'loading'> {
  /** The server-side aggregate data source: returns the full distinct option set (string or {value,label?,count?}).
   *  An unstable reference is fine -- it is forwarded through a ref internally, so no duplicate requests. */
  fetchOptions: () => Promise<readonly ServerSelectOptionInput[] | null | undefined>;
  /** A change forces a refetch (post-write count refreshes and the like); no refetch by default. */
  epoch?: unknown;
  /** The options-loaded callback: for pages that need the option data for other purposes (such as overview stats). */
  onOptionsLoaded?: (options: { value: string; label: string; count?: number }[]) => void;
}

export type ServerSelectOption = { value: string; label: string; count?: number };

export function normalizeServerSelectOptions(
  items: readonly ServerSelectOptionInput[],
): ServerSelectOption[] {
  return items.map((item) => {
    if (typeof item === 'string') return { value: item, label: item };
    return { value: item.value, label: item.label ?? item.value, count: item.count };
  });
}

export default function ServerOptionsSelect({
  fetchOptions,
  epoch,
  onOptionsLoaded,
  ...rest
}: ServerOptionsSelectProps) {
  const [options, setOptions] = useState<ServerSelectOption[]>([]);
  const [loading, setLoading] = useState(false);
  // fetchOptions being a fresh closure on every render is the norm (inline arrow functions); forwarding through a ref
  // keeps load's reference stable, keeping effect-dep churn from causing a request storm.
  const fetcherRef = useRef(fetchOptions);
  fetcherRef.current = fetchOptions;
  const loadedRef = useRef(onOptionsLoaded);
  loadedRef.current = onOptionsLoaded;

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const items = await fetcherRef.current();
      const normalized = normalizeServerSelectOptions(items ?? []);
      setOptions(normalized);
      loadedRef.current?.(normalized);
    } catch {
      // On option-aggregation failure keep the previous options; no error toast (filter availability comes first)
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load, epoch]);

  // Top-bar game/environment switch -> the full option set refetches with the scope
  useScopeReload(load);

  return (
    <Select
      showSearch
      allowClear
      optionFilterProp="label"
      loading={loading}
      options={options.map((option) => ({
        value: option.value,
        label: option.count == null ? option.label : `${option.label} (${option.count})`,
      }))}
      {...rest}
    />
  );
}
