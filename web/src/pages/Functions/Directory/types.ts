import type { LocalizedText } from '@/types/dashboard';

export type I18N = LocalizedText;

export type SummaryRow = {
  id: string;
  enabled?: boolean;
  displayName?: I18N;
  summary?: I18N;
  resource?: string;
  operation?: string;
  tags?: string[];
  version?: string;
  /** The function-level minimum SDK version gate (undefined when not configured) */
  minVersion?: string;
  /**
   * Open-scope summary: open = the number of envs exposing this function, total = the number of envs with a saved whitelist.
   * undefined = the whitelist fetch failed (unknown); total = 0 = the game is open by default (no whitelist configured).
   */
  assignmentScope?: { open: number; total: number };
};

export type DetailRow = SummaryRow & {
  description?: I18N;
  author?: string;
  createdAt?: string;
  updatedAt?: string;
  instances?: number;
};
