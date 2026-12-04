import { request } from '@umijs/max';
import type {
  BindingSelectorSyncReport,
  Diagnostic,
  PageSpec,
  PageSpecDraft,
  PageSpecDraftSummary,
  PageVersionItem,
} from '@/types/dashboard';

const BASE = '/api/v1/pages';

/** List query params (#30): filtering and pagination are fully pushed down to the server; the frontend must not fetch everything and compute locally. */
export type PageDraftListParams = {
  resourceKey?: string;
  status?: PageSpecDraft['status'];
  keyword?: string;
  page?: number;
  pageSize?: number;
};

/** GET /pages/resources aggregate item: the resources involved by pages in the scope and their page counts (#13 dropdown options) */
export interface PageResourceOption {
  resourceKey: string;
  pageCount: number;
}

type PageDraftListResponse = {
  items?: PageSpecDraftSummary[];
  /** total is the filtered, pre-pagination hit count (server-provided; the frontend renders the pager from it) */
  total?: number;
  page?: number;
  pageSize?: number;
};

type PageDraftResponse = PageSpecDraft;

export type PageSavePayload = PageSpec & {
  draftRevision: number;
};

type PageSaveResponse = {
  pageKey: string;
  draftRevision: number;
};

type PageValidateResponse = {
  valid: boolean;
  diagnostics: Diagnostic[];
};

type PagePreviewResponse = {
  page: PageSpec;
};

type PagePublishResponse = {
  pageKey: string;
  published: boolean;
  publishedVersion: number;
};

type PageUnpublishResponse = {
  pageKey: string;
  published: boolean;
};

type PageVersionsResponse = {
  currentDraftRevision: number;
  currentPublishedVersion?: number;
  total?: number;
  items: PageVersionItem[];
};

type PageVersionDetailResponse = {
  version: number;
  status: string;
  message?: string;
  createdAt: string;
  createdBy?: string;
  page: PageSpec;
};

type PageRollbackResponse = {
  pageKey: string;
  draftRevision: number;
};

export type PageRegenerateResponse = {
  pageKey: string;
  draftRevision: number;
  page: PageSpecDraft;
  diagnostics?: Diagnostic[];
  quality: 'ready' | 'basic' | 'needs_review';
};

export type PageSyncSelectorsPayload = {
  draftRevision: number;
  dryRun: boolean;
  bindingIds?: string[];
};

type PageSyncSelectorsResponse = {
  pageKey: string;
  dryRun: boolean;
  applied: boolean;
  draftRevision: number;
  syncedBindings: BindingSelectorSyncReport[];
  remainingDiagnostics?: Diagnostic[];
  /** Automation convergence: when fully adapted and published, the server automatically continues the publish */
  autoPublished?: boolean;
  autoPublishError?: string;
};

export type PageDraftListResult = {
  items: PageSpecDraftSummary[];
  total: number;
  page: number;
  pageSize: number;
};

/** Draft list (#30): server-side filtering (resource association / status / keyword) + server-side pagination. */
export async function listPageDrafts(params?: PageDraftListParams): Promise<PageDraftListResult> {
  const response = await request<PageDraftListResponse>(BASE, {
    method: 'GET',
    params,
  });
  return {
    items: Array.isArray(response?.items) ? response.items : [],
    total: response?.total ?? 0,
    page: response?.page ?? params?.page ?? 1,
    pageSize: response?.pageSize ?? params?.pageSize ?? 0,
  };
}

/** Page resource aggregation (#13): the filter dropdown options come from the server, not derived from the list. */
export async function listPageResources(): Promise<PageResourceOption[]> {
  const response = await request<{ items?: PageResourceOption[] }>(`${BASE}/resources`, {
    method: 'GET',
  });
  return Array.isArray(response?.items) ? response.items : [];
}

export async function getPageDraft(pageKey: string): Promise<PageSpecDraft> {
  return request<PageDraftResponse>(`${BASE}/${encodeURIComponent(pageKey)}`, {
    method: 'GET',
  });
}

export async function savePageDraft(payload: PageSavePayload): Promise<PageSaveResponse> {
  return request<PageSaveResponse>(`${BASE}/${encodeURIComponent(payload.pageKey)}`, {
    method: 'PUT',
    data: payload,
  });
}

export async function regeneratePageDraft(
  pageKey: string,
  draftRevision: number,
): Promise<PageRegenerateResponse> {
  return request<PageRegenerateResponse>(`${BASE}/${encodeURIComponent(pageKey)}/regenerate`, {
    method: 'POST',
    data: { draftRevision },
    // #31: the 409 conflict is handled by the page (informed confirm + retry with details.current),
    // global error handling with only a toast would turn a recoverable conflict into a dead end
    skipErrorHandler: true,
  });
}

export async function syncPageSelectors(
  pageKey: string,
  payload: PageSyncSelectorsPayload,
): Promise<PageSyncSelectorsResponse> {
  return request<PageSyncSelectorsResponse>(
    `${BASE}/${encodeURIComponent(pageKey)}/sync-selectors`,
    {
      method: 'POST',
      data: payload,
    },
  );
}

export async function validatePageDraft(pageKey: string): Promise<PageValidateResponse> {
  return request<PageValidateResponse>(`${BASE}/${encodeURIComponent(pageKey)}/validate`, {
    method: 'POST',
  });
}

export async function previewPageDraft(pageKey: string): Promise<PageSpec> {
  const response = await request<PagePreviewResponse>(
    `${BASE}/${encodeURIComponent(pageKey)}/preview`,
    {
      method: 'POST',
    },
  );
  if (!response?.page) {
    throw new Error(`page preview returned empty page: ${pageKey}`);
  }
  return response.page;
}

export async function publishPageDraft(
  pageKey: string,
  draftRevision: number,
): Promise<PagePublishResponse> {
  return request<PagePublishResponse>(`${BASE}/${encodeURIComponent(pageKey)}/publish`, {
    method: 'POST',
    data: { draftRevision },
  });
}

export async function unpublishPage(pageKey: string): Promise<PageUnpublishResponse> {
  return request<PageUnpublishResponse>(`${BASE}/${encodeURIComponent(pageKey)}/unpublish`, {
    method: 'POST',
  });
}

/** Mount response: pageKey + the current menuId (null = unmounted). */
export interface PageMenuResponse {
  pageKey: string;
  menuId: number | null;
}

/**
 * Mounts the page into a menu (menuId non-null) or unmounts it (null).
 * Mounting reads the draft table and takes effect immediately, no page resubmission needed;
 * requires pages:edit.
 */
export async function updatePageMenu(
  pageKey: string,
  menuId: number | null,
): Promise<PageMenuResponse> {
  return request<PageMenuResponse>(`${BASE}/${encodeURIComponent(pageKey)}/menu`, {
    method: 'PUT',
    data: { menuId },
  });
}

export async function listPageVersions(
  pageKey: string,
  params?: { limit?: number; offset?: number },
): Promise<PageVersionsResponse> {
  return request<PageVersionsResponse>(`${BASE}/${encodeURIComponent(pageKey)}/versions`, {
    method: 'GET',
    params,
  });
}

export async function getPageVersion(
  pageKey: string,
  version: number,
): Promise<PageVersionDetailResponse> {
  return request<PageVersionDetailResponse>(
    `${BASE}/${encodeURIComponent(pageKey)}/versions/${encodeURIComponent(String(version))}`,
    { method: 'GET' },
  );
}

export async function rollbackPageDraft(
  pageKey: string,
  version: number,
  expectedDraftRevision: number,
): Promise<PageRollbackResponse> {
  return request<PageRollbackResponse>(`${BASE}/${encodeURIComponent(pageKey)}/rollback`, {
    method: 'POST',
    data: { versionId: String(version), expectedDraftRevision },
  });
}

// F: one-click publish all (ready/basic proposals go through the real accept-and-publish chain)
export type PageBulkResult = {
  total: number;
  published?: string[];
  unpublished?: string[];
  skipped?: string[];
  failed?: { pageKey: string; error: string }[];
};

export async function bulkPublishPages(): Promise<PageBulkResult> {
  return request<PageBulkResult>('/api/v1/pages/bulk-publish', { method: 'POST' });
}

export async function bulkUnpublishPages(): Promise<PageBulkResult> {
  return request<PageBulkResult>('/api/v1/pages/bulk-unpublish', { method: 'POST' });
}

/** One-click republish of the contract-change queue: when pageKeys is empty, every stale published page in the scope is processed. */
export async function bulkRepublishPages(pageKeys?: string[]): Promise<PageBulkResult> {
  return request<PageBulkResult>('/api/v1/pages/bulk-republish', {
    method: 'POST',
    data: pageKeys ? { pageKeys } : {},
  });
}

/** Pages skipped during bulk selector sync (governance/version and other drift that cannot be fixed by sync; diagnostics passed through). */
export type PageBulkSyncSkipped = {
  pageKey: string;
  reason: string;
  manual?: Diagnostic[];
};

/** Bulk selector sync result: the sync only writes drafts; going live still needs bulk-republish. */
export type PageBulkSyncSelectorsResult = {
  total: number;
  synced?: string[];
  skipped?: PageBulkSyncSkipped[];
  failed?: { pageKey: string; error: string }[];
};

/** Stale selector for bulk-syncing the contract-change queue: when pageKeys is empty, every contract-change page in the scope is processed. */
export async function bulkSyncPageSelectors(
  pageKeys?: string[],
): Promise<PageBulkSyncSelectorsResult> {
  return request<PageBulkSyncSelectorsResult>('/api/v1/pages/bulk-sync-selectors', {
    method: 'POST',
    data: pageKeys ? { pageKeys } : {},
  });
}
