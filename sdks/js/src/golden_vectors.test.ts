/**
 * CR-FIX-05 cross-SDK behavioral contract golden vector tests (JavaScript SDK face).
 *
 * Reads proto/contracts/golden_vectors.json (language-neutral byte vectors) and asserts that
 * this SDK's newMessage output matches the vector frame byte for byte and that parseMessage
 * recovers (version, msgId, reqId, body). A drift in wire semantics fails the test.
 */
import { readFileSync } from 'fs';
import { resolve } from 'path';
import { newMessage, parseMessage, VERSION_1, MSG_REGISTER_REQUEST, MSG_HEARTBEAT_REQUEST, MSG_TASK_EVENT } from './protocol';

interface GoldenVec {
  msgId: string;
  reqId: string;
  body: string;
  frame: string;
}

interface GoldenFile {
  version: number;
  vectors: Record<string, GoldenVec>;
}

function loadGolden(): GoldenFile {
  // The tests live in sdks/js/src/, three levels up to the repo root.
  const p = resolve(__dirname, '..', '..', '..', 'proto', 'contracts', 'golden_vectors.json');
  return JSON.parse(readFileSync(p, 'utf8')) as GoldenFile;
}

function hex(s: string): Buffer {
  return Buffer.from(s, 'hex');
}

function msgIdFromHex(s: string): number {
  return parseInt(s, 16);
}

describe('golden vectors wire frames', () => {
  const gf = loadGolden();

  for (const [name, vec] of Object.entries(gf.vectors)) {
    it(`encodes and decodes ${name}`, () => {
      const body = hex(vec.body);
      const wantFrame = hex(vec.frame);
      const msgId = msgIdFromHex(vec.msgId);
      const reqId = parseInt(vec.reqId, 16);

      const got = newMessage(msgId, reqId, body);
      expect(got).toEqual(wantFrame);

      const parsed = parseMessage(wantFrame);
      expect(parsed.version).toBe(VERSION_1);
      expect(parsed.msgId).toBe(msgId);
      expect(parsed.reqId).toBe(reqId);
      expect(parsed.body).toEqual(body);
    });
  }

  it('uses known msgIds from the contract surface', () => {
    const v = gf.vectors;
    expect(msgIdFromHex(v.register_request.msgId)).toBe(MSG_REGISTER_REQUEST);
    expect(msgIdFromHex(v.heartbeat_request.msgId)).toBe(MSG_HEARTBEAT_REQUEST);
    expect(msgIdFromHex(v.task_event.msgId)).toBe(MSG_TASK_EVENT);
  });
});
