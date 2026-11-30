package tcp

// RPC error response encoding (AUD-002).
//
// Error responses were previously built by string concatenation in two places
// (executionWorker in internal/transport/tcp/server.go and handleInboundRequest
// in core/transport/tcp/mux_conn.go) as `{"error":"..."}`: quotes, backslashes
// and newlines broke JSON, so client json.Unmarshal failed. This file unifies
// encoding under encoding/json (standard escaping) and builds a typed failure
// response by msgID. Non-Invoke RPCs used to return an empty body, decoded as a
// zero-value response, leaving errors only in server logs, invisible to clients.
//
// Honest boundary: some response types (ListProcesses/ListServices/ListCronJobs/
// GetSupervisorLog/GetSystemInfo/StartTask/Heartbeat/Register, etc.) have no
// error/success channel in their wire contract, so RPCFailureBody returns nil
// (empty body); the transport can only log handler errors. See the notes in
// docs/review/aud-cov-002 for the full list of these types.

import (
	"encoding/json"
	"strconv"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

// errorPayload is the structured error document in InvokeResponse.Payload; field
// order is fixed (Error first, SupportedVersions second) because a test asserts
// byte equality (internal/transport/tcp/server_test.go TestServer_UnsupportedVersionRejectsRequestAndKeepsSession).
type errorPayload struct {
	Error string `json:"error"`
	// SupportedVersions is set only on protocol version rejection; other errors omit it.
	SupportedVersions []int `json:"supportedVersions,omitempty"`
}

// EncodeErrorPayload renders the `{"error": errText}` document with the standard
// JSON encoder; on encoding failure it falls back to a safe constant.
func EncodeErrorPayload(errText string) []byte {
	raw, err := json.Marshal(errorPayload{Error: errText})
	if err != nil {
		return []byte(`{"error":"rpc error"}`)
	}
	return raw
}

// EncodeVersionRejectedPayload is the version-rejection document: besides the
// error text it carries our supported versions for an exact range hint (N-1 compat).
func EncodeVersionRejectedPayload(version int, versions []int) []byte {
	raw, err := json.Marshal(errorPayload{
		Error:             "unsupported protocol version: " + strconv.Itoa(version),
		SupportedVersions: versions,
	})
	if err != nil {
		return []byte(`{"error":"unsupported protocol version"}`)
	}
	return raw
}

// InvokeErrorBody is the failure response body for Invoke requests: the error
// document is carried in InvokeResponse.Payload using standard encoding.
func InvokeErrorBody(errText string) []byte {
	return mustMarshalInvoke(EncodeErrorPayload(errText))
}

// InvokeVersionRejectedBody is the response body for protocol version rejection.
// It keeps the existing InvokeResponse envelope (SDK reads the payload and reports
// supportedVersions) and only unifies document encoding with the standard encoder.
func InvokeVersionRejectedBody(version int, versions []int) []byte {
	return mustMarshalInvoke(EncodeVersionRejectedPayload(version, versions))
}

func mustMarshalInvoke(payload []byte) []byte {
	body, err := proto.Marshal(&sdkv1.InvokeResponse{Payload: payload})
	if err != nil {
		return nil
	}
	return body
}

// RPCFailureBody builds the failure body for the RPC identified by msgID, so clients
// detect the error via the response's own failure channel instead of a zero value
// (Success true / empty list). nil means no failure channel (see file header).
func RPCFailureBody(reqMsgID uint32, errText string) []byte {
	var resp proto.Message
	switch reqMsgID {
	case protocol.MsgInvokeRequest:
		return InvokeErrorBody(errText)
	case protocol.MsgGetTaskResultRequest:
		resp = &sdkv1.GetTaskResultResponse{State: "failed", Error: errText}
	case protocol.MsgRestartProcessRequest:
		resp = &opsv1.RestartProcessResponse{Success: false, Message: errText}
	case protocol.MsgStopProcessRequest:
		resp = &opsv1.StopProcessResponse{Success: false, Message: errText}
	case protocol.MsgStartProcessRequest:
		resp = &opsv1.StartProcessResponse{Success: false, Message: errText}
	case protocol.MsgUpdateProcessRequest:
		resp = &opsv1.UpdateProcessResponse{Success: false, Message: errText}
	case protocol.MsgSchedulePauseRequest:
		resp = &opsv1.SchedulePauseResponse{Success: false, Message: errText}
	case protocol.MsgPushFileRequest:
		resp = &opsv1.PushFileResponse{Success: false, Message: errText}
	case protocol.MsgExecuteCommandRequest:
		resp = &opsv1.ExecuteCommandResponse{Success: false, Error: errText}
	default:
		// Types without a failure channel (ListProcesses/ListServices/ListCronJobs/
		// GetSupervisorLog/GetSystemInfo/StartTask/Heartbeat/Register/...): the wire
		// contract cannot express a handler error, so the caller can only log it.
		// Returning nil keeps the empty-body semantics and avoids unparseable bytes.
		return nil
	}
	body, err := proto.Marshal(resp)
	if err != nil {
		return nil
	}
	return body
}
