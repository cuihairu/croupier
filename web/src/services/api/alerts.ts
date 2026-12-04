import { request } from '@umijs/max';
import type { JSONValue } from '@/types/dashboard';

// ============================================================================
// Type definitions
// ============================================================================

export interface AlertDetails {
  [key: string]: JSONValue;
}

export interface Alert {
  id: string;
  type: string;
  level: string;
  message: string;
  source: string;
  status: string;
  details?: AlertDetails;
  createdAt: string;
}

export interface AlertsListParams {
  page?: number;
  pageSize?: number;
  level?: string;
  status?: string;
}

export interface AlertsListResponse {
  items: Alert[];
  total: number;
  page: number;
  pageSize: number;
}

export interface SilenceMatchers {
  [key: string]: JSONValue;
}

export interface Silence {
  id: string;
  alertType: string;
  matchers?: SilenceMatchers;
  startAt: string;
  endAt: string;
  createdBy: string;
}

export interface SilencesListResponse {
  items: Silence[];
}

// ============================================================================
// API functions
// ============================================================================

/**
 * Fetches the alert list
 */
export async function listAlerts(params?: AlertsListParams) {
  return request<AlertsListResponse>('/api/v1/alerts', {
    method: 'GET',
    params,
  });
}

/**
 * Silences an alert
 */
export async function silenceAlert(id: string, duration: number, reason?: string) {
  return request<void>(`/api/v1/alerts/${id}/silence`, {
    method: 'POST',
    data: { duration, reason },
  });
}

/**
 * Fetches the silence-rule list
 */
export async function listAlertSilences() {
  return request<SilencesListResponse>('/api/v1/alerts/silences', {
    method: 'GET',
  });
}

/**
 * Deletes a silence rule
 */
export async function deleteAlertSilence(id: string) {
  return request<void>(`/api/v1/alerts/silences/${id}`, {
    method: 'DELETE',
  });
}
