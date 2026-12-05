/**
 * Idle-connection frame tearing regression (root cause of the 2026-09-11 production node demo 90s reconnect loop):
 *
 * The read loop previously wrapped readFrame with readFrameWithTimeout (a 1s idle timeout). The timeout only let
 * the current wait round exit; the pending readFrame -> readExact could not be cancelled, so an idle connection
 * accumulated one more concurrent read every second. When a data frame arrived, several readMore calls raced
 * socket.read(n): one read consumed the 4-byte length prefix while the rest treated the first 4 payload bytes
 * as a length prefix, and frame parsing fell apart completely. Consequence: agent keepalive probes and
 * heartbeat responses got lost, the session was declared dead, and the SDK re-registered in a 90s loop.
 *
 * Fix: the read loop became a single reader blocking directly on readFrame; pending readExact reads can be
 * woken by close/error and the resolve path cleans up listeners. The cases below failed before the fix and pass after it.
 */

import { createServer, Server, Socket } from "net";
import { TCPTransport } from "./tcp_transport";
import {
  MSG_PROVIDER_HEARTBEAT_REQUEST,
  MSG_PROVIDER_HEARTBEAT_RESPONSE,
  getResponseMsgId,
} from "./protocol";

const VERSION = 0x01;

interface DecodedFrame {
  msgId: number;
  reqId: number;
  body: Buffer;
}

function encodeMessage(msgId: number, reqId: number, body: Buffer): Buffer {
  const header = Buffer.alloc(8);
  header.writeUInt8(VERSION, 0);
  header.writeUIntBE(msgId, 1, 3);
  header.writeUInt32BE(reqId, 4);
  return Buffer.concat([header, body]);
}

function frame(payload: Buffer): Buffer {
  const prefix = Buffer.alloc(4);
  prefix.writeUInt32BE(payload.length, 0);
  return Buffer.concat([prefix, payload]);
}

/** A real-TCP fake agent: frame protocol parsing and echo only, no business semantics */
class FrameAgent {
  private server: Server;
  private socket: Socket | null = null;
  private frames: DecodedFrame[] = [];
  private waiters: Array<{
    predicate: (f: DecodedFrame) => boolean;
    resolve: (f: DecodedFrame) => void;
  }> = [];
  private buffer = Buffer.alloc(0);
  address = "";

  constructor() {
    this.server = createServer((socket) => {
      this.socket = socket;
      socket.on("data", (chunk: Buffer) => this.feed(chunk));
    });
  }

  private feed(chunk: Buffer): void {
    this.buffer = Buffer.concat([this.buffer, chunk]);
    for (;;) {
      if (this.buffer.length < 4) {
        return;
      }
      const size = this.buffer.readUInt32BE(0);
      if (this.buffer.length < 4 + size) {
        return;
      }
      const payload = this.buffer.subarray(4, 4 + size);
      this.buffer = this.buffer.subarray(4 + size);
      if (payload.length >= 8) {
        const decoded: DecodedFrame = {
          msgId: payload.readUIntBE(1, 3),
          reqId: payload.readUInt32BE(4),
          body: Buffer.from(payload.subarray(8)),
        };
        const idx = this.waiters.findIndex((w) => w.predicate(decoded));
        if (idx >= 0) {
          const [w] = this.waiters.splice(idx, 1);
          w.resolve(decoded);
        } else {
          this.frames.push(decoded);
        }
      }
    }
  }

  async start(): Promise<string> {
    return new Promise((resolve) => {
      this.server.listen(0, "127.0.0.1", () => {
        const addr = this.server.address();
        if (addr && typeof addr === "object") {
          this.address = `127.0.0.1:${addr.port}`;
        }
        resolve(this.address);
      });
    });
  }

  waitFrame(
    predicate: (f: DecodedFrame) => boolean,
    timeoutMs = 3000,
  ): Promise<DecodedFrame> {
    const idx = this.frames.findIndex(predicate);
    if (idx >= 0) {
      const [f] = this.frames.splice(idx, 1);
      return Promise.resolve(f);
    }
    return new Promise((resolve, reject) => {
      const timer = setTimeout(
        () => reject(new Error("timed out waiting for frame")),
        timeoutMs,
      );
      this.waiters.push({
        predicate,
        resolve: (f) => {
          clearTimeout(timer);
          resolve(f);
        },
      });
    });
  }

  send(msgId: number, reqId: number, body: Buffer): void {
    this.socket?.write(frame(encodeMessage(msgId, reqId, body)));
  }

  /** Simulates the agent keepalive probe: sends a heartbeat request and waits for the pong */
  async probe(reqId: number): Promise<DecodedFrame> {
    this.send(MSG_PROVIDER_HEARTBEAT_REQUEST, reqId, Buffer.alloc(0));
    return this.waitFrame(
      (f) => f.msgId === MSG_PROVIDER_HEARTBEAT_RESPONSE && f.reqId === reqId,
      2000,
    );
  }

  destroyClientConnection(): void {
    this.socket?.destroy();
  }

  async close(): Promise<void> {
    this.socket?.destroy();
    await new Promise<void>((resolve) => {
      this.server.close(() => resolve());
    });
  }
}

describe("TCPTransport idle-connection frame integrity", () => {
  let agent: FrameAgent;
  let transport: TCPTransport;

  beforeEach(async () => {
    agent = new FrameAgent();
    const address = await agent.start();
    transport = new TCPTransport({ address, timeoutMs: 5000 });
    await transport.connect();
  });

  afterEach(async () => {
    transport.close();
    await agent.close();
  });

  it("answers a keepalive probe after an idle period (no concurrent-read tearing)", async () => {
    transport.setHandler(() => Buffer.alloc(0));

    // Idle for 3s: before the fix 2-3 concurrent readExact calls piled up (each 1s timeout leaked one),
    // and the probe frame was torn apart by the concurrent reads; after the fix the read loop has a single blocking reader and frames stay intact.
    await new Promise((r) => setTimeout(r, 3000));

    const pong = await agent.probe(9001);
    expect(pong.msgId).toBe(MSG_PROVIDER_HEARTBEAT_RESPONSE);
    expect(pong.reqId).toBe(9001);
  });

  it("round-trips a call after an idle period", async () => {
    // Starting a request-response round after idling: the read path is still intact and pending routing is unaffected by the idle period.
    await new Promise((r) => setTimeout(r, 1500));

    const callPromise = transport.call(
      MSG_PROVIDER_HEARTBEAT_REQUEST,
      Buffer.from("ping"),
    );
    const req = await agent.waitFrame(
      (f) => f.msgId === MSG_PROVIDER_HEARTBEAT_REQUEST && f.body.length > 0,
    );
    agent.send(MSG_PROVIDER_HEARTBEAT_RESPONSE, req.reqId, Buffer.from("pong"));

    const [respMsgId, respBody] = await callPromise;
    expect(respMsgId).toBe(getResponseMsgId(MSG_PROVIDER_HEARTBEAT_REQUEST));
    expect(respBody.toString()).toBe("pong");
  });

  it("fails pending calls promptly when the peer drops the connection", async () => {
    // On remote disconnect the read loop must exit immediately and wake pending calls (instead of waiting for the request timeout),
    // so the heartbeat layer above can trigger a reconnect quickly.
    const callPromise = transport.call(
      MSG_PROVIDER_HEARTBEAT_REQUEST,
      Buffer.alloc(0),
    );
    await agent.waitFrame((f) => f.msgId === MSG_PROVIDER_HEARTBEAT_REQUEST);
    agent.destroyClientConnection();

    await expect(callPromise).rejects.toThrow(/connection closed/);
    expect(transport.isConnected()).toBe(false);
  });
});
