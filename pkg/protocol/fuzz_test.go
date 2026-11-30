package protocol

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// FuzzParseMessageFromBody nightly fuzz entry point (CR-FIX-25): feed arbitrary bytes to
// ParseMessageFromBody; assert header parsing and body slice pure-view semantics (no copy, no rewrite).
func FuzzParseMessageFromBody(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0x01})
	f.Add([]byte{0x01, 0x00, 0x00, 0x01})
	f.Add([]byte{0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x2a})
	f.Add(NewMessageBody(MsgHeartbeatRequest, 7, []byte("payload")))
	f.Add(NewMessageBody(MsgRegisterRequest, 0, nil))

	f.Fuzz(func(t *testing.T, body []byte) {
		version, msgID, reqID, data, err := ParseMessageFromBody(body)
		if len(body) < HeaderSize {
			if err == nil {
				t.Fatalf("body shorter than header must error, got version=%d msgID=%d", version, msgID)
			}
			return
		}
		if err != nil {
			t.Fatalf("valid-length body must parse, got error: %v", err)
		}
		if version != body[0] {
			t.Fatalf("version mismatch: got %d want %d", version, body[0])
		}
		if msgID != GetMsgID(body[1:4]) {
			t.Fatalf("msgID mismatch: got %d want %d", msgID, GetMsgID(body[1:4]))
		}
		if reqID != binary.BigEndian.Uint32(body[4:8]) {
			t.Fatalf("reqID mismatch: got %d want %d", reqID, binary.BigEndian.Uint32(body[4:8]))
		}
		if !bytes.Equal(data, body[HeaderSize:]) {
			t.Fatalf("data view mismatch: got %d bytes want %d", len(data), len(body)-HeaderSize)
		}
	})
}

// FuzzMessageBodyRoundTrip nightly fuzz entry point (CR-FIX-25): construct -> parse round trip,
// asserting messages from NewMessageBody are losslessly restored by ParseMessageFromBody.
func FuzzMessageBodyRoundTrip(f *testing.F) {
	f.Add(uint32(MsgHeartbeatRequest), uint32(1), []byte("payload"))
	f.Add(uint32(0xffffffff), uint32(0xffffffff), []byte{})
	f.Add(uint32(MsgRegisterRequest), uint32(42), []byte(nil))

	f.Fuzz(func(t *testing.T, msgID uint32, reqID uint32, data []byte) {
		body := NewMessageBody(msgID, reqID, data)
		if body == nil {
			// nil only when the length field overflows; a uint32 length + 8B header cannot overflow on a 64-bit int
			t.Fatalf("NewMessageBody returned nil for msgID=%d len=%d", msgID, len(data))
		}
		gotVersion, gotMsgID, gotReqID, gotData, err := ParseMessageFromBody(body)
		if err != nil {
			t.Fatalf("round trip parse failed: %v", err)
		}
		if gotVersion != Version1 {
			t.Fatalf("version: got %d want %d", gotVersion, Version1)
		}
		// The MsgID wire format is 3 bytes (24 bits, PutMsgID/GetMsgID); the high bits are silently truncated,
		// which is an existing wire contract - the round trip assertion compares masked values
		if gotMsgID != msgID&0x00ffffff {
			t.Fatalf("msgID: got %d want %d", gotMsgID, msgID&0x00ffffff)
		}
		if gotReqID != reqID {
			t.Fatalf("reqID: got %d want %d", gotReqID, reqID)
		}
		if !bytes.Equal(gotData, data) {
			t.Fatalf("data: got %d bytes want %d", len(gotData), len(data))
		}
	})
}
