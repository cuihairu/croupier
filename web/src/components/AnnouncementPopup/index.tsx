import React, { useCallback, useEffect, useState } from 'react';
import { Modal, Tag } from 'antd';
import { request, useIntl } from '@umijs/max';
import MarkdownText from '../MarkdownText';

/**
 * The post-login announcement popup (OPEN-ISSUES #17).
 *
 * The backend /announcements/active has always existed (announcement.Active) and the admin side can
 * check "popup on login", but the frontend previously had **no consumer at all** -- popup announcements
 * never actually popped.
 *
 * Behavior:
 * - After the authenticated mount (rendered in app.tsx childrenRender when isAuthed), fetch the active list;
 * - announcements with shouldPopup=true are shown one by one in a Modal;
 * - on confirm, POST /announcements/:id/dismiss (the server lands announcement_reads idempotently per
 *   user, so it will not pop again on the next login); when dismiss fails, sessionStorage backstops it
 *   for the rest of the session.
 */
type ActiveAnnouncement = {
  id: number;
  title: string;
  contentMd: string;
  audience: string;
  shouldPopup: boolean;
};

// The server-side dismiss is the authoritative dedup; sessionStorage only backstops when the dismiss request fails,
// keeping the same announcement from popping repeatedly within one session.
const SESSION_SHOWN_KEY = 'announcement_popup_shown';

function readShownIds(): number[] {
  try {
    const parsed: unknown = JSON.parse(sessionStorage.getItem(SESSION_SHOWN_KEY) || '[]');
    return Array.isArray(parsed) ? parsed.filter((v): v is number => typeof v === 'number') : [];
  } catch {
    return [];
  }
}

function markShown(id: number): void {
  try {
    sessionStorage.setItem(SESSION_SHOWN_KEY, JSON.stringify([...readShownIds(), id]));
  } catch {
    // Skip the backstop when storage is unavailable (worst case: it pops once more on the next page visit)
  }
}

export default function AnnouncementPopup() {
  const intl = useIntl();
  const [queue, setQueue] = useState<ActiveAnnouncement[]>([]);

  useEffect(() => {
    let cancelled = false;
    const load = async () => {
      try {
        const resp = await request<{ items?: ActiveAnnouncement[] }>(
          '/api/v1/announcements/active',
          { method: 'GET' },
        );
        if (cancelled) return;
        const shown = readShownIds();
        setQueue(
          (resp?.items || []).filter((item) => item.shouldPopup && !shown.includes(item.id)),
        );
      } catch {
        // Announcements are enrichment: a fetch failure (unauthorized/network) stays silent and never blocks the page
      }
    };
    void load();
    return () => {
      cancelled = true;
    };
  }, []);

  const current = queue[0];

  const handleOk = useCallback(async () => {
    const item = queue[0];
    if (!item) return;
    try {
      await request(`/api/v1/announcements/${item.id}/dismiss`, { method: 'POST' });
    } catch {
      // Server confirmation failed: no more pops this session (sessionStorage); the server still delivers on the next login
    }
    markShown(item.id);
    setQueue((prev) => prev.slice(1));
  }, [queue]);

  // The Modal's onCancel is synonymous with onOk: announcements accept only "Got it"; they cannot be refused into never appearing
  return (
    <Modal
      open={Boolean(current)}
      title={
        <span data-testid="announcement-popup-title">
          {current?.title ||
            intl.formatMessage({ id: 'app.announcement.popup.title', defaultMessage: '系统公告' })}
        </span>
      }
      onOk={() => void handleOk()}
      onCancel={() => void handleOk()}
      okText={intl.formatMessage({ id: 'app.announcement.popup.ack', defaultMessage: '知道了' })}
      cancelButtonProps={{ style: { display: 'none' } }}
      okButtonProps={{ 'data-testid': 'announcement-popup-ack' } as never}
      closable={false}
      keyboard={false}
      mask={{ closable: false }}
      width={560}
    >
      {/* contentMd is Markdown (#50): rendered as a controlled subset, with scrolling semantics kept on the container */}
      <div style={{ maxHeight: '50vh', overflow: 'auto' }}>
        <MarkdownText source={current?.contentMd || ''} />
      </div>
      {current?.audience === 'role' && (
        <Tag color="purple">
          {intl.formatMessage({
            id: 'app.announcement.popup.roleOnly',
            defaultMessage: '面向指定角色',
          })}
        </Tag>
      )}
    </Modal>
  );
}
