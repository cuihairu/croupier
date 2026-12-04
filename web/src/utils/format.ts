/**
 * Formatting utility functions
 *
 * Provides human-friendly data formatting
 */

import { getIntl } from '@umijs/max';

/**
 * Formats a byte count into a human-readable string
 * @example formatBytes(1024) => "1 KB"
 * @example formatBytes(1048576) => "1 MB"
 * @example formatBytes(1073741824) => "1 GB"
 */
export function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B';
  if (bytes < 0) return '-';
  const k = 1024;
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const i = Math.floor(Math.log(bytes) / Math.log(k));
  const value = bytes / Math.pow(k, i);
  // Pick the right decimal places by size
  if (value >= 100) return Math.round(value) + ' ' + sizes[i];
  if (value >= 10) return value.toFixed(1) + ' ' + sizes[i];
  return value.toFixed(2) + ' ' + sizes[i];
}

/**
 * Formats a percentage
 * @example formatPercent(75.5) => "75.5%"
 * @example formatPercent(100) => "100%"
 */
export function formatPercent(value: number): string {
  if (value >= 100) return '100%';
  if (value <= 0) return '0%';
  return value.toFixed(1) + '%';
}

/**
 * Formats a duration
 * @example formatDuration(30) => "30s"
 * @example formatDuration(90) => "1min"
 * @example formatDuration(3600) => "1h"
 */
export function formatDuration(seconds: number): string {
  // Unit words are evaluated at call time via getIntl (a SelectLang switch refreshes the whole page and re-evaluates)
  if (seconds < 60) {
    return getIntl().formatMessage(
      { id: 'utils.format.duration.second', defaultMessage: `${seconds}秒` },
      { value: seconds },
    );
  }
  if (seconds < 3600) {
    const minutes = Math.floor(seconds / 60);
    return getIntl().formatMessage(
      { id: 'utils.format.duration.minute', defaultMessage: `${minutes}分钟` },
      { value: minutes },
    );
  }
  if (seconds < 86400) {
    const hours = Math.floor(seconds / 3600);
    return getIntl().formatMessage(
      { id: 'utils.format.duration.hour', defaultMessage: `${hours}小时` },
      { value: hours },
    );
  }
  const days = Math.floor(seconds / 86400);
  return getIntl().formatMessage(
    { id: 'utils.format.duration.day', defaultMessage: `${days}天` },
    { value: days },
  );
}

/**
 * Formats a number (adds thousands separators)
 * @example formatNumber(1234567) => "1,234,567"
 */
export function formatNumber(value: number): string {
  return value.toLocaleString('zh-CN');
}

/**
 * Formats a date-time
 * @example formatDateTime("2024-01-01T12:00:00Z") => "2024-01-01 12:00:00"
 * @example formatDateTime("2024-01-01T12:00:00Z", true) => "2024-01-01 20:00:00 (UTC+08:00)"
 */
export function formatDateTime(dateStr: string, withTz = false): string {
  if (!dateStr) return '-';
  try {
    const date = new Date(dateStr);
    // Invalid values are returned as-is (GUX-006): new Date does not throw, and a NaN time leaks below as
    // an "Invalid Date (UTC±xx)" concatenation; callers needing an explicit label use the semantic layer's rendering.
    if (Number.isNaN(date.getTime())) return dateStr;
    const formatted = date.toLocaleString('zh-CN', {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
    });
    if (!withTz) return formatted;
    // D5: explicit timezone label (browser-local offset, UTC±HH:MM) -- no timezone guessing from field names.
    const offsetMin = -date.getTimezoneOffset();
    const sign = offsetMin >= 0 ? '+' : '-';
    const abs = Math.abs(offsetMin);
    const hh = String(Math.floor(abs / 60)).padStart(2, '0');
    const mm = String(abs % 60).padStart(2, '0');
    return `${formatted} (UTC${sign}${hh}:${mm})`;
  } catch {
    return dateStr;
  }
}
