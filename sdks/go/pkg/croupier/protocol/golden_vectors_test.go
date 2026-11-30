package protocol

// CR-FIX-05 cross-SDK behavior-level contract golden vector tests (Go SDK side).
// Reads proto/contracts/golden_vectors.json (language-neutral byte vectors) and
// asserts that this SDK's NewMessageBody output matches the vector frame byte
// for byte, and that ParseMessageFromBody can recover
// (version, msgId, reqId, body). Any wire semantics drift fails the test.

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	agentv1 "github.com/cuihairu/croupier/sdks/go/pkg/pb/croupier/agent/v1"
	sdkv1 "github.com/cuihairu/croupier/sdks/go/pkg/pb/croupier/sdk/v1"
	"google.golang.org/protobuf/proto"
)

type goldenVec struct {
	MsgID string `json:"msgId"`
	ReqID string `json:"reqId"`
	Body  string `json:"body"`
	Frame string `json:"frame"`
}

type goldenFile struct {
	Version int                  `json:"version"`
	Vectors map[string]goldenVec `json:"vectors"`
}

func loadGolden(t *testing.T) goldenFile {
	t.Helper()
	// Locate from the repository root: this test file lives in
	// sdks/go/pkg/croupier/protocol/, five levels up to the root.
	p := filepath.Join("..", "..", "..", "..", "..", "proto", "contracts", "golden_vectors.json")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read golden vectors: %v", err)
	}
	var gf goldenFile
	if err := json.Unmarshal(data, &gf); err != nil {
		t.Fatalf("parse golden vectors: %v", err)
	}
	return gf
}

func decodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

func TestGoldenVectors_WireFrames(t *testing.T) {
	gf := loadGolden(t)
	for name, vec := range gf.Vectors {
		t.Run(name, func(t *testing.T) {
			body := decodeHex(t, vec.Body)
			wantFrame := decodeHex(t, vec.Frame)

			mid, rid := msgIDFromVec(t, vec)
			got := NewMessageBody(mid, rid, body)
			if string(got) != string(wantFrame) {
				t.Errorf("NewMessageBody frame mismatch:\n got %s\nwant %s",
					hex.EncodeToString(got), hex.EncodeToString(wantFrame))
			}

			// Decode and recover.
			version, gotMsgID, gotReqID, gotBody, err := ParseMessageFromBody(wantFrame)
			if err != nil {
				t.Fatalf("ParseMessageFromBody: %v", err)
			}
			if version != Version1 {
				t.Errorf("version = %d, want %d", version, Version1)
			}
			if gotMsgID != mid {
				t.Errorf("msgId = 0x%06x, want 0x%06x", gotMsgID, mid)
			}
			if gotReqID != rid {
				t.Errorf("reqId = %d, want %d", gotReqID, rid)
			}
			if string(gotBody) != string(body) {
				t.Errorf("body mismatch: got %x want %x", gotBody, body)
			}
		})
	}
}

func msgIDFromVec(t *testing.T, vec goldenVec) (uint32, uint32) {
	t.Helper()
	mid, err := hex.DecodeString(vec.MsgID)
	if err != nil {
		t.Fatalf("bad msgId: %v", err)
	}
	reqID, err := hex.DecodeString(vec.ReqID)
	if err != nil {
		t.Fatalf("bad reqId: %v", err)
	}
	msgID := uint32(mid[0])<<16 | uint32(mid[1])<<8 | uint32(mid[2])
	rid := uint32(reqID[0])<<24 | uint32(reqID[1])<<16 | uint32(reqID[2])<<8 | uint32(reqID[3])
	return msgID, rid
}

// Vector bodies are not opaque bytes: they must be decoded per message type
// into the declared semantic fields and re-encoded back byte for byte —
// any protobuf schema drift (field number/type/semantics) fails the test.
func TestGoldenVectors_TypedBodies(t *testing.T) {
	gf := loadGolden(t)

	t.Run("register_request", func(t *testing.T) {
		vec, ok := gf.Vectors["register_request"]
		if !ok {
			t.Fatal("register_request vector missing")
		}
		body := decodeHex(t, vec.Body)
		var req agentv1.RegisterRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Fatalf("unmarshal RegisterRequest: %v", err)
		}
		if req.GetAgentId() != "agent-golden" || req.GetVersion() != "1.2.3" ||
			req.GetGameId() != "demo" || req.GetEnv() != "dev" || req.GetTtlSeconds() != 300 {
			t.Fatalf("register fields = %q %q %q %q ttl %d",
				req.GetAgentId(), req.GetVersion(), req.GetGameId(), req.GetEnv(), req.GetTtlSeconds())
		}
		if len(req.GetFunctions()) != 1 {
			t.Fatalf("functions = %d, want 1", len(req.GetFunctions()))
		}
		fn := req.GetFunctions()[0]
		if fn.GetId() != "player.ban" || fn.GetVersion() != "1.0.0" || fn.GetResource() != "player" ||
			fn.GetOperation() != "ban" || fn.GetRisk() != "high" || !fn.GetEnabled() ||
			fn.GetCapability() != "action" || fn.GetExecution() != "sync" {
			t.Fatalf("function descriptor = %+v", fn)
		}
		reEnc, err := proto.Marshal(&req)
		if err != nil {
			t.Fatalf("re-marshal: %v", err)
		}
		if string(reEnc) != string(body) {
			t.Errorf("re-marshal mismatch:\n got %s\nwant %s", hex.EncodeToString(reEnc), vec.Body)
		}
	})

	t.Run("heartbeat_request", func(t *testing.T) {
		vec, ok := gf.Vectors["heartbeat_request"]
		if !ok {
			t.Fatal("heartbeat_request vector missing")
		}
		var hb agentv1.HeartbeatRequest
		if err := proto.Unmarshal(decodeHex(t, vec.Body), &hb); err != nil {
			t.Fatalf("unmarshal HeartbeatRequest: %v", err)
		}
		reEnc, err := proto.Marshal(&hb)
		if err != nil {
			t.Fatalf("re-marshal: %v", err)
		}
		if len(reEnc) != 0 {
			t.Errorf("empty heartbeat re-marshal = %x, want empty", reEnc)
		}
	})

	t.Run("task_event", func(t *testing.T) {
		vec, ok := gf.Vectors["task_event"]
		if !ok {
			t.Fatal("task_event vector missing")
		}
		body := decodeHex(t, vec.Body)
		var evt sdkv1.TaskEvent
		if err := proto.Unmarshal(body, &evt); err != nil {
			t.Fatalf("unmarshal TaskEvent: %v", err)
		}
		if evt.GetTaskId() != "task-123" || evt.GetType() != "completed" {
			t.Fatalf("task event = %q %q", evt.GetTaskId(), evt.GetType())
		}
		reEnc, err := proto.Marshal(&evt)
		if err != nil {
			t.Fatalf("re-marshal: %v", err)
		}
		if string(reEnc) != string(body) {
			t.Errorf("re-marshal mismatch:\n got %s\nwant %s", hex.EncodeToString(reEnc), vec.Body)
		}
	})
}
