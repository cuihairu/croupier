import React, { useEffect, useRef, useState } from 'react';
import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import {
  openDevopsSessionStream,
  resizeDevopsSession,
  sendDevopsSessionInput,
  type DevopsSessionSSEPayload,
} from '@/services/api/devopsSessions';
import { message } from 'antd';
import type { SSEStream } from '@/services/core/http';

/** Terminal connection status (for panel display: drawer header and status bar). */
export type DevopsTerminalStatus = 'connecting' | 'connected' | 'reconnecting' | 'ended' | 'error';

export type DevopsTerminalProps = {
  sessionId: string;
  /** Initial window: after the container fit, resize the server to the real size. */
  cols: number;
  rows: number;
  onStatus?: (status: DevopsTerminalStatus, outcome?: string) => void;
};

const INPUT_BUSY_WINDOW_MS = 1500;

/** Request error status code (the shape of umi request's error.response.status). */
function errorCode(err: unknown): number | undefined {
  if (typeof err !== 'object' || err === null) return undefined;
  const status = (err as { response?: { status?: unknown } }).response?.status;
  return typeof status === 'number' ? status : undefined;
}

function decodeFrame(data: string): Uint8Array {
  const binary = atob(data);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
  return bytes;
}

/** Session terminal: xterm renders the pty byte stream, keyboard input goes downstream via the
 * input endpoint, and window changes sync via the resize endpoint. When the SSE stream drops
 * (session closed or revoked), a final line is written and downstream stops; the session is not
 * closed automatically -- closing is an explicit action (recorded as devops.session_close). */
export default function DevopsTerminal({ sessionId, cols, rows, onStatus }: DevopsTerminalProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const streamRef = useRef<SSEStream | null>(null);
  const endedRef = useRef(false);
  const busyWarnedAtRef = useRef(0);
  const onStatusRef = useRef(onStatus);
  const [ended, setEnded] = useState<string | null>(null);

  useEffect(() => {
    onStatusRef.current = onStatus;
  });

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return undefined;

    const term = new Terminal({
      cols,
      rows,
      cursorBlink: true,
      scrollback: 4000,
      // the panel inherits the page font family, avoiding a dependency on installed monospace fonts (containers/browsers ship monospace).
      fontFamily: 'monospace',
      fontSize: 13,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(container);
    termRef.current = term;
    try {
      fit.fit();
    } catch {
      // the drawer's first-frame container height can be 0: ResizeObserver re-fits on the first frame.
    }
    endedRef.current = false;

    const report = (status: DevopsTerminalStatus, outcome?: string) => {
      onStatusRef.current?.(status, outcome);
    };
    report('connecting');

    const stream = openDevopsSessionStream(sessionId);
    streamRef.current = stream;
    stream.addEventListener('output', (event) => {
      // malformed frames injected by the relay/network must not blow up the whole terminal (a frame parse failure drops only that frame).
      let payload: DevopsSessionSSEPayload;
      try {
        payload = JSON.parse(event.data || '{}') as DevopsSessionSSEPayload;
      } catch (err) {
        console.error('[devops-terminal] malformed output frame dropped', err);
        return;
      }
      if (!payload?.data) return;
      try {
        term.write(decodeFrame(payload.data));
      } catch (err) {
        console.error('[devops-terminal] failed to write output frame', err);
      }
    });
    stream.addEventListener('end', (event) => {
      let outcome = '';
      try {
        const payload = JSON.parse(event.data || '{}') as DevopsSessionSSEPayload;
        outcome = payload?.outcome || '';
      } catch (err) {
        // a malformed end frame must still close the session out (outcome defaults); the session must never stay stuck open.
        console.error('[devops-terminal] malformed end frame', err);
      }
      endedRef.current = true;
      setEnded(outcome || 'ended');
      term.write(`\r\n\x1b[33m[会话结束${outcome ? `：${outcome}` : ''}]\x1b[0m\r\n`);
      report('ended', outcome || undefined);
      stream.close();
    });
    stream.addEventListener('error', () => {
      if (!endedRef.current) report('reconnecting');
    });
    stream.onopen = () => {
      if (!endedRef.current) report('connected');
    };

    term.onData((data) => {
      if (endedRef.current) return;
      void sendDevopsSessionInput(sessionId, data).catch((err) => {
        if (errorCode(err) === 429) {
          const now = Date.now();
          if (now - busyWarnedAtRef.current > INPUT_BUSY_WINDOW_MS) {
            busyWarnedAtRef.current = now;
            message.warning('输入通道繁忙（session_busy），本段输入已丢弃，请稍后重试');
          }
          return;
        }
        console.error('[devops-terminal] input failed', err);
      });
    });
    term.onResize(({ cols: nextCols, rows: nextRows }) => {
      if (endedRef.current) return;
      void resizeDevopsSession(sessionId, nextCols, nextRows).catch(() => {
        /* window resize is best-effort: a failure drops only that one sync and does not interrupt the session */
      });
    });

    const observer = new ResizeObserver(() => {
      try {
        fit.fit();
      } catch {
        /* fit throws when the container size is 0: wait for the next size change */
      }
    });
    observer.observe(container);

    return () => {
      observer.disconnect();
      stream.close();
      streamRef.current = null;
      term.dispose();
      termRef.current = null;
    };
    // changes to sessionId/cols/rows rebuild (the drawer remounts per session key); onStatus goes through
    // onStatusRef, synced every render, and stays out of the dependency array (a callback identity change must not remount the terminal).
  }, [sessionId, cols, rows]);

  return (
    <div
      ref={containerRef}
      data-testid="devops-terminal"
      style={{
        height: '100%',
        minHeight: 360,
        background: '#000',
        padding: 4,
        overflow: 'hidden',
      }}
    >
      {ended ? (
        <div
          style={{
            position: 'absolute',
            top: 8,
            right: 12,
            color: '#d9d9d9',
            background: '#222',
            padding: '2px 8px',
            borderRadius: 4,
          }}
        >
          会话已结束
        </div>
      ) : null}
    </div>
  );
}
