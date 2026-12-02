/**
 * TCP Transport Layer for Croupier JavaScript SDK
 *
 * Implements bidirectional multiplexed TCP transport for communication
 * with Croupier Agent using a single TCP connection.
 *
 * Wire Protocol:
 *   Frame:   [4-byte length prefix (big-endian)][payload]
 *   Payload: [8-byte header][protobuf body]
 *   Header:  Version(1B) + MsgID(3B) + RequestID(4B)
 *
 * Request messages have odd MsgID, Response messages have even MsgID.
 * Multiple concurrent request/response pairs multiplex on the same connection.
 */

import os from "os";
import { readFileSync } from "fs";
import { Socket, createConnection, isIP, TcpSocketConnectOpts } from "net";
import { connect as tlsConnect, ConnectionOptions, TLSSocket } from "tls";
import { getResponseMsgId, isControlRequest } from "./protocol";

/** Frame constants */
const FRAME_HEADER_BYTES = 4; // 4-byte big-endian length prefix
const MAX_FRAME_BYTES = 32 * 1024 * 1024; // 32 MB

/** Extract a message from an unknown thrown value */
function errMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

/**
 * Read exactly n bytes from socket.
 *
 * A pending read must be wakeable (rejected) by connection close/error, otherwise
 * the read coroutine hangs forever after close(); both the resolve and reject paths
 * must remove the attached readable/error/close/end listeners to avoid leaking 2+
 * listeners per frame (MaxListenersExceededWarning).
 */
function readExact(socket: Socket, n: number): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    const data = Buffer.allocUnsafe(n);
    let offset = 0;
    let settled = false;

    const cleanup = () => {
      socket.removeListener("readable", readMore);
      socket.removeListener("error", onError);
      socket.removeListener("close", onClosed);
      socket.removeListener("end", onClosed);
    };

    const finish = (err: Error | null) => {
      if (settled) {
        return;
      }
      settled = true;
      cleanup();
      if (err) {
        reject(err);
      } else {
        resolve(data);
      }
    };

    const onError = (err: Error) => finish(err);
    const onClosed = () => finish(new Error("connection closed"));

    const readMore = () => {
      if (settled) {
        return;
      }
      const chunk = socket.read(n - offset);
      if (chunk === null) {
        socket.once("readable", readMore);
        return;
      }
      chunk.copy(data, offset);
      offset += chunk.length;
      if (offset >= n) {
        finish(null);
      } else {
        readMore();
      }
    };

    socket.once("error", onError);
    socket.once("close", onClosed);
    socket.once("end", onClosed);
    readMore();
  });
}

/** Write a length-prefixed frame to socket */
function writeFrame(socket: Socket, payload: Buffer): void {
  const header = Buffer.allocUnsafe(FRAME_HEADER_BYTES);
  header.writeUInt32BE(payload.length, 0);
  socket.write(Buffer.concat([header, payload]));
}

/** Read a length-prefixed frame from socket */
async function readFrame(socket: Socket): Promise<Buffer> {
  const header = await readExact(socket, FRAME_HEADER_BYTES);
  const size = header.readUInt32BE(0);
  if (size === 0) {
    return Buffer.allocUnsafe(0);
  }
  if (size > MAX_FRAME_BYTES) {
    throw new Error(`frame too large: ${size} > ${MAX_FRAME_BYTES}`);
  }
  return readExact(socket, size);
}

/** Pending request tracker */
interface PendingCall {
  resolve: () => void;
  respMsgId: number;
  respBody: Buffer;
  error: Error | null;
}

/** TCP Transport configuration */
export interface TCPTransportConfig {
  address?: string;
  timeoutMs?: number;
  connectTimeoutMs?: number; // Connection timeout (separate from request timeout)
  // Inbound processing concurrency (fixed worker pool, preventing read-loop head-of-line
  // blocking -- one slow handler stalling every request on the connection).
  // 0/unset = os.cpus().length; queue capacity = workers * 4, and when full a busy
  // error response is returned immediately (the Agent's failover takes over).
  inboundWorkers?: number;
  tlsEnabled?: boolean;
  tlsCertFile?: string;
  tlsKeyFile?: string;
  tlsCaFile?: string;
  tlsServerName?: string;
  tlsInsecureSkipVerify?: boolean;
}

/** Inbound request handler */
export type RequestHandler = (
  msgId: number,
  reqId: number,
  body: Buffer,
) => Promise<Buffer> | Buffer;

/**
 * Bidirectional multiplexed TCP transport.
 *
 * A single TCP connection supports:
 * - **Outbound requests** via `call()` (send request, wait for response)
 * - **Inbound requests** via a handler callback (agent pushes invoke/task)
 */
export class TCPTransport {
  private address: string;
  private timeoutMs: number;
  private connectTimeoutMs: number;
  private tlsEnabled: boolean;
  private tlsCertFile: string;
  private tlsKeyFile: string;
  private tlsCaFile: string;
  private tlsServerName: string;
  private tlsInsecureSkipVerify: boolean;

  private socket: Socket | null = null;
  private connected = false;
  private requestId = 0;
  private writeLock = Promise.resolve();

  // Connection epoch (AUD-060): nextEpoch is the allocator (connect takes a number,
  // close advances it) and epoch is the epoch of the currently active connection.
  // In-flight dials, read loops, pending calls, and the inbound queue are all bound
  // to their own epoch -- after close or reconnect, leftovers from an old epoch
  // (late sessions/read loops/queue residue) only affect their own connection and
  // no longer pollute the new one.
  private epoch = 0;
  private nextEpoch = 0;

  // pending request_id -> PendingCall
  private pending: Map<number, PendingCall> = new Map();

  private running = false;

  // inbound request handler
  private handler: RequestHandler | null = null;
  // Inbound worker pool: the read loop only enqueues; handlers are consumed at fixed concurrency.
  private inboundQueue: Array<{ msgId: number; reqId: number; body: Buffer }> =
    [];
  private inboundWorkersRunning = 0;
  private inboundWorkerLimit = 0;
  // Control lane: heartbeat/registration/drain get a dedicated queue + single concurrency (dual lane, aligned with Go MuxConn)
  private controlQueue: Array<{ msgId: number; reqId: number; body: Buffer }> =
    [];
  private controlWorkerRunning = false;

  constructor(config: TCPTransportConfig = {}) {
    this.inboundWorkerLimit =
      config.inboundWorkers && config.inboundWorkers > 0
        ? config.inboundWorkers
        : Math.max(2, os.cpus().length);
    this.address = config.address ?? "127.0.0.1:19091";
    this.timeoutMs = config.timeoutMs ?? 30000;
    this.connectTimeoutMs = config.connectTimeoutMs ?? 5000;
    this.tlsEnabled = config.tlsEnabled ?? false;
    this.tlsCertFile = config.tlsCertFile ?? "";
    this.tlsKeyFile = config.tlsKeyFile ?? "";
    this.tlsCaFile = config.tlsCaFile ?? "";
    this.tlsServerName = config.tlsServerName ?? "";
    this.tlsInsecureSkipVerify = config.tlsInsecureSkipVerify ?? false;
  }

  /** Set handler for inbound requests from the remote peer */
  setHandler(handler: RequestHandler): void {
    this.handler = handler;
  }

  /** Set the connection timeout (separate from request timeout) */
  setConnectTimeout(timeoutMs: number): void {
    this.connectTimeoutMs = timeoutMs;
  }

  /** Connect to the remote endpoint with timeout */
  async connect(): Promise<void> {
    if (this.connected) {
      return;
    }

    const addr = this.stripScheme(this.address);
    const [host, portStr] = addr.split(":");
    const port = parseInt(portStr, 10);

    // This dial gets its own epoch: concurrent/sequential dials each take a number,
    // and close or a newer dial expires the old epoch (AUD-060).
    const gen = ++this.nextEpoch;

    // Create a promise that resolves when connection is established
    let socket: Socket | null = null;
    let timeout: NodeJS.Timeout | null = null;
    const cleanup = () => {
      if (timeout) {
        clearTimeout(timeout);
        timeout = null;
      }
      socket?.removeListener(
        this.tlsEnabled ? "secureConnect" : "connect",
        onConnect,
      );
      socket?.removeListener("error", onError);
    };
    const onConnect = () => {
      cleanup();
      // istanbul ignore next -- by the time the connect event fires, the closure's socket is always assigned
      if (!socket) {
        return;
      }
      // TLS mode waits for secureConnect (the session may only be established after
      // the handshake completes). Belt-and-braces check: when rejectUnauthorized=false
      // lets a socket through, authorized can still be false; the session may only be
      // established when verification is explicitly skipped (AUD-074).
      if (socket instanceof TLSSocket && !this.tlsInsecureSkipVerify) {
        if (!socket.authorized) {
          socket.destroy();
          rejectConnect?.(
            new Error(
              `Failed to connect to ${this.address}: TLS certificate validation failed: ${socket.authorizationError}`,
            ),
          );
          return;
        }
      }
      if (gen !== this.nextEpoch) {
        // Stale epoch: close() or a newer dial happened while this dial was in flight --
        // discard the late session outright; do not establish it or take over the current
        // connection (AUD-060). The pending connect() fails immediately instead of waiting
        // for the dial timeout.
        socket.destroy();
        rejectConnect?.(new Error("connection closed"));
        return;
      }
      this.epoch = gen;
      this.socket = socket;
      this.connected = true;
      this.running = true;
      this.startReader();
      resolveConnect?.();
    };
    const onError = (err: Error) => {
      cleanup();
      socket?.destroy();
      // TLS handshake/certificate validation failures must produce an explicit error (AUD-074): block session establishment.
      const reason = this.tlsEnabled
        ? `TLS handshake failed: ${err.message}`
        : err.message;
      rejectConnect?.(
        new Error(`Failed to connect to ${this.address}: ${reason}`),
      );
    };
    let resolveConnect: (() => void) | null = null;
    let rejectConnect: ((reason?: Error) => void) | null = null;
    // Create the dial timeout promise first: even a synchronous dial failure (e.g. an
    // unreadable certificate file) then clears the timer, leaving no dangling 5s handle
    // in the event loop.
    const timeoutPromise = new Promise<void>((_, reject) => {
      timeout = setTimeout(() => {
        cleanup();
        socket?.destroy();
        reject(
          new Error(
            `Connection timeout to ${this.address} after ${this.connectTimeoutMs}ms`,
          ),
        );
      }, this.connectTimeoutMs);
    });

    const connectionPromise = new Promise<void>((resolve, reject) => {
      resolveConnect = resolve;
      rejectConnect = reject;
      try {
        socket = this.dialSocket(host, port);
      } catch (err) {
        cleanup();
        rejectConnect?.(
          new Error(
            `Failed to connect to ${this.address}: ${errMessage(err)}`,
          ),
        );
        return;
      }
      // TLS: wait for secureConnect (handshake complete); plaintext: wait for connect.
      socket.once(this.tlsEnabled ? "secureConnect" : "connect", onConnect);
      socket.once("error", onError);
      socket.setTimeout(this.timeoutMs);
    });

    await Promise.race([connectionPromise, timeoutPromise]);
  }

  /**
   * Dial per configuration (AUD-074): with tlsEnabled=true perform a real TLS dial
   * (previously the TLS options were only stored and the dial was always plain TCP),
   * otherwise plain TCP.
   * Semantics aligned with the Go SDK transport (sdks/go/pkg/croupier/transport/config.go
   * createTLSConfig): CA / client certificate + private key are read from files; an
   * explicit serverName takes priority; by default, for non-IP hostnames SNI=host and
   * for IP addresses no SNI is sent; certificate validation failure errors out during
   * the handshake, blocking session establishment.
   */
  private dialSocket(host: string, port: number): Socket {
    if (!this.tlsEnabled) {
      return createConnection({ host, port, family: 4 } as TcpSocketConnectOpts);
    }

    // family is passed through net.connect (not listed in tls.ConnectionOptions types, but supported at runtime).
    const opts: ConnectionOptions & { family?: number } = {
      host,
      port,
      family: 4,
      rejectUnauthorized: !this.tlsInsecureSkipVerify,
    };
    const servername = this.tlsServerName || (isIP(host) ? "" : host);
    if (servername) {
      opts.servername = servername;
    }
    if (this.tlsCaFile) {
      try {
        opts.ca = readFileSync(this.tlsCaFile);
      } catch (err) {
        throw new Error(
          `failed to read TLS CA file "${this.tlsCaFile}": ${errMessage(err)}`,
        );
      }
    }
    if (this.tlsCertFile && this.tlsKeyFile) {
      try {
        opts.cert = readFileSync(this.tlsCertFile);
        opts.key = readFileSync(this.tlsKeyFile);
      } catch (err) {
        throw new Error(
          `failed to read TLS client certificate/key "${this.tlsCertFile}", "${this.tlsKeyFile}": ${errMessage(err)}`,
        );
      }
    }
    return tlsConnect(opts);
  }

  /** Close the connection and release resources */
  close(): void {
    // Advancing the epoch must happen unconditionally: even when "not connected" there
    // can be an in-flight dial -- the old code returned early when !connected, so after
    // close a late session was still established (AUD-060).
    // Idempotent: repeated close is just a harmless no-op.
    this.nextEpoch += 1;
    this.epoch = 0;
    this.running = false;
    this.connected = false;

    if (this.socket) {
      try {
        // destroy may fire the error event asynchronously; the read loop's error listener
        // was already removed when the read loop exited, so attach an empty listener to
        // avoid an uncaught exception.
        this.socket.once("error", () => {});
        this.socket.destroy();
      } catch {
        // ignore
      }
      this.socket = null;
    }

    // The inbound/control queues belong only to the dead connection: clear them so messages
    // from the old connection are never processed across epochs (AUD-060).
    this.inboundQueue.length = 0;
    this.controlQueue.length = 0;

    // fail all pending calls
    for (const p of this.pending.values()) {
      p.error = new Error("connection closed");
      p.resolve();
    }
    this.pending.clear();
  }

  /** Check if connected */
  isConnected(): boolean {
    return this.connected;
  }

  /**
   * Send a request and block until the matching response arrives.
   * Returns (response_msg_type, response_body)
   */
  async call(msgType: number, data: Buffer): Promise<[number, Buffer]> {
    const sock = this.socket;
    if (!this.connected || !sock) {
      throw new Error("Not connected");
    }

    this.requestId = (this.requestId + 1) & 0xffffffff;
    const reqId = this.requestId;

    // istanbul ignore next -- the placeholder resolve is always overwritten by the donePromise executor
    const placeholderResolve: () => void = () => {};
    const pending: PendingCall = {
      resolve: placeholderResolve,
      respMsgId: 0,
      respBody: Buffer.allocUnsafe(0),
      error: null,
    };
    const donePromise = new Promise<void>((resolve) => {
      pending.resolve = resolve;
    });
    this.pending.set(reqId, pending);

    try {
      const message = newMessage(msgType, reqId, data);
      await this.writeLock;
      // Pre-write check: after close/reconnect, calls from an old epoch no longer write frames to the new connection (AUD-060).
      if (!this.connected || this.socket !== sock || sock.destroyed) {
        throw new Error("connection closed");
      }
      this.writeLock = (async () => {
        writeFrame(sock, message);
      })();

      // wait for response
      let timeout: NodeJS.Timeout | null = null;
      const timeoutPromise = new Promise<void>((_, reject) => {
        timeout = setTimeout(
          () => reject(new Error("timeout")),
          this.timeoutMs,
        );
      });

      try {
        await Promise.race([donePromise, timeoutPromise]);
      } finally {
        if (timeout) {
          clearTimeout(timeout);
        }
      }

      if (pending.error) {
        throw pending.error;
      }

      return [pending.respMsgId, pending.respBody];
    } finally {
      this.pending.delete(reqId);
    }
  }

  /** Send a response frame (used by inbound-request handler) */
  sendResponse(msgType: number, reqId: number, data: Buffer): void {
    if (!this.connected || !this.socket) {
      return;
    }
    const message = newMessage(msgType, reqId, data);
    writeFrame(this.socket, message);
  }

  /** Start background reader loop */
  private startReader(): void {
    // The read loop binds its own connection epoch and socket (AUD-060): it reads only
    // from the captured sock, and its exit condition includes an epoch check -- after
    // close and reconnect, an old read loop still blocked on this epoch's read will not
    // take over the new connection's socket or wrongly clear the new connection's pending
    // calls (multiple readers racing on socket.read scramble frame parsing completely).
    // The read loop blocks directly on readFrame (single reader), so an idle connection
    // produces no concurrent reads -- previously readFrameWithTimeout exited the wait on
    // a 1s idle timeout, but a pending readFrame->readExact is not cancellable, so each
    // idle second added another concurrent read; when a data frame arrived, multiple
    // readMore calls raced on socket.read(n): one consumed the 4-byte length prefix while
    // the rest treated the first 4 bytes of the payload as the length prefix, scrambling
    // frame parsing completely (the root cause of lost probe/heartbeat responses and the
    // agent declaring the session dead via keepalive).
    const gen = this.epoch;
    // startReader is only called by onConnect after this.socket is assigned (existing tests
    // that call it directly via the internal handle also run within the same epoch), so the
    // non-null assertion holds here.
    const sock = this.socket as Socket;
    const readLoop = async () => {
      try {
        while (this.running && this.socket === sock && this.epoch === gen) {
          const frame = await readFrame(sock);
          if (frame.length < 8) {
            continue;
          }

          const [version, msgId, reqId, body] = parseMessage(frame);

          if (isResponse(msgId)) {
            const pending = this.pending.get(reqId);
            if (pending) {
              pending.respMsgId = msgId;
              pending.respBody = body;
              pending.resolve();
            }
          } else if (isRequest(msgId)) {
            this.dispatchInbound(msgId, reqId, body);
          }
        }
      } catch {
        // Read failure (peer closed/network error/oversized frame): exit the read loop and let finally clean up.
      } finally {
        // Exit not caused by an explicit close (peer disconnect/read error): this epoch's
        // connection is no longer usable. Mark disconnected and wake all pending calls so
        // that an upper-layer heartbeat failure triggers a reconnect -- otherwise pending
        // calls only discover the dead connection when their individual requests time out.
        // Skip the cleanup when the epoch has already advanced (close/reconnect took over):
        // pending calls and state belong to the current epoch (AUD-060).
        if (this.epoch === gen && this.running) {
          this.connected = false;
          this.running = false;
          for (const p of this.pending.values()) {
            p.error = new Error("connection closed");
            p.resolve();
          }
          this.pending.clear();
        }
      }
    };

    readLoop().catch(() => {});
  }

  /** The read loop only enqueues: dual-lane dispatch (aligned with Go MuxConn).

   * - Control messages (heartbeat/registration/drain) -> dedicated lane, never rejected
   * - Business messages -> handler consumed at fixed concurrency; when the queue is full,
   *   a busy response is returned immediately (failover)
   */
  private dispatchInbound(msgId: number, reqId: number, body: Buffer): void {
    if (isControlRequest(msgId)) {
      this.controlQueue.push({ msgId, reqId, body });
      if (!this.controlWorkerRunning) {
        this.controlWorkerRunning = true;
        void this.controlWorkerLoop();
      }
      return;
    }
    const capacity = this.inboundWorkerLimit * 4;
    if (this.inboundQueue.length >= capacity) {
      // Queue full: return an empty/error response immediately; the Agent-side failover takes over.
      this.sendResponse(getResponseMsgId(msgId), reqId, Buffer.alloc(0));
      return;
    }
    this.inboundQueue.push({ msgId, reqId, body });
    if (this.inboundWorkersRunning < this.inboundWorkerLimit) {
      this.inboundWorkersRunning += 1;
      void this.inboundWorkerLoop();
    }
  }

  private async controlWorkerLoop(): Promise<void> {
    for (;;) {
      const task = this.controlQueue.shift();
      if (!task) {
        this.controlWorkerRunning = false;
        return;
      }
      await this.handleInbound(task.msgId, task.reqId, task.body);
    }
  }

  private async inboundWorkerLoop(): Promise<void> {
    for (;;) {
      const task = this.inboundQueue.shift();
      if (!task) {
        this.inboundWorkersRunning -= 1;
        return;
      }
      await this.handleInbound(task.msgId, task.reqId, task.body);
    }
  }

  private async handleInbound(
    msgId: number,
    reqId: number,
    body: Buffer,
  ): Promise<void> {
    if (!this.handler) {
      return;
    }
    try {
      const respBody = await this.handler(msgId, reqId, body);
      const respMsgId = getResponseMsgId(msgId);
      this.sendResponse(respMsgId, reqId, respBody);
    } catch {
      // error, ignore
    }
  }

  private stripScheme(address: string): string {
    if (address.includes("://")) {
      return address.split("://")[1];
    }
    return address;
  }
}

/** Protocol constants */
const VERSION = 0x01;
const HEADER_SIZE = 8;

/** Create a new message: [version(1) | msg_id(3) | req_id(4)][body] */
function newMessage(msgId: number, reqId: number, body: Buffer): Buffer {
  const header = Buffer.allocUnsafe(HEADER_SIZE);
  header.writeUInt8(VERSION, 0);
  header.writeUIntBE(msgId, 1, 3);
  header.writeUInt32BE(reqId, 4);
  return Buffer.concat([header, body]);
}

/** Parse message: [version(1) | msg_id(3) | req_id(4)][body] */
function parseMessage(frame: Buffer): [number, number, number, Buffer] {
  const version = frame.readUInt8(0);
  const msgId = frame.readUIntBE(1, 3);
  const reqId = frame.readUInt32BE(4);
  const body = frame.subarray(HEADER_SIZE);
  return [version, msgId, reqId, body];
}

/** Check if message ID is a response (even number) */
function isResponse(msgId: number): boolean {
  return (msgId & 0x01) === 0;
}

/** Check if message ID is a request (odd number) */
function isRequest(msgId: number): boolean {
  return (msgId & 0x01) === 0x01;
}
