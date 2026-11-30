// Package protocol implements the Croupier wire protocol.
//
// Message Format:
//
//	Header (8 bytes):
//	  ┌─────────┬──────────┬─────────────────┐
//	  │ Version │ MsgID    │ RequestID       │
//	  │ (1B)    │ (3B)     │ (4B)            │
//	  └─────────┴──────────┴─────────────────┘
//
//	Body: protobuf serialized message
//
// Request messages have odd MsgID, Response messages have even MsgID.
// The RequestID is used to match responses to their requests.
package protocol

import (
	"encoding/binary"
	"fmt"
	"math"
	"sync"
)

const (
	// Version1 is the current protocol version.
	Version1 = 0x01

	// MinSupportedVersion is the oldest wire protocol version this build
	// accepts. Versions below it are rejected per-request (session kept).
	// N-1 compatibility: bump Version1 and keep the previous version here
	// during the transition window, then remove it after deprecation.
	MinSupportedVersion = Version1

	// HeaderSize is the fixed size of the message header in bytes.
	HeaderSize = 8 // Version(1) + MsgID(3) + RequestID(4)
)

// SupportedVersions returns the sorted list of wire protocol versions this
// build accepts. It is used to populate rejection payloads so a peer can
// report a precise supported range instead of a bare failure.
//
// The list is derived from the accepted window, so when the N-1 floor is
// opened (MinSupportedVersion < Version1) rejection payloads report the old
// versions too, instead of under-reporting as current-only.
func SupportedVersions() []int {
	versions := make([]int, 0, int(Version1)-int(MinSupportedVersion)+1)
	for v := int(Version1); v >= int(MinSupportedVersion); v-- {
		versions = append(versions, v)
	}
	return versions
}

// IsSupportedVersion reports whether a wire protocol version is within the
// accepted window [MinSupportedVersion, Version1].
func IsSupportedVersion(version uint8) bool {
	return version >= MinSupportedVersion && version <= Version1
}

// ErrVersionConflict reports an in-window frame version that deviates from
// the version already locked for the connection (AUD-101 sticky negotiation).
type ErrVersionConflict struct{ Locked, Got uint8 }

func (e *ErrVersionConflict) Error() string {
	return fmt.Sprintf("frame version %d deviates from negotiated version %d", e.Got, e.Locked)
}

// Negotiation owns the per-connection negotiated frame version (AUD-101).
//
// The header version doubles as the negotiation carrier — v1 defines no
// explicit handshake. The initiator stamps its maximum supported version on
// the first frame; the receiver locks the connection to the first supported
// inbound version, and every later frame on that connection (requests,
// responses, proactive events) carries the negotiated version. A fresh TCP
// connection negotiates from scratch.
//
// Before the first supported frame the negotiated version reports the local
// maximum, which is exactly what pre-negotiation writes (unversioned
// rejections) stamped historically (Version1).
type Negotiation struct {
	mu      sync.Mutex
	locked  bool
	version uint8
	min     uint8
	max     uint8
}

// NewNegotiation builds a Negotiation over the package default accepted
// window [MinSupportedVersion, Version1].
func NewNegotiation() *Negotiation {
	return NewNegotiationWindow(MinSupportedVersion, Version1)
}

// NewNegotiationWindow builds a Negotiation over an explicit accepted
// window. Production callers use NewNegotiation; the explicit window exists
// so tests can rehearse the next version bump (N/N-1 mixes) before Version1
// moves.
func NewNegotiationWindow(min, max uint8) *Negotiation {
	// panic-ok: construction-time invariant - an illegal version window (min=0 or max<min) has no reasonable return form,
	// surfacing it at construction is better than a zero-value Negotiation silently emitting it.
	if min == 0 || max < min {
		panic(fmt.Sprintf("protocol: invalid version window [%d,%d]", min, max))
	}
	return &Negotiation{version: max, min: min, max: max}
}

// Offer records the peer's frame version. When unlocked it locks the
// negotiated version to peer (peer must be inside the accepted window) and
// returns it; when already locked it returns the negotiated version, or an
// ErrVersionConflict when the peer deviates from the locked version.
func (n *Negotiation) Offer(peer uint8) (uint8, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.locked {
		if peer != n.version {
			return n.version, &ErrVersionConflict{Locked: n.version, Got: peer}
		}
		return n.version, nil
	}
	if peer < n.min || peer > n.max {
		return n.version, fmt.Errorf("version %d outside supported window [%d,%d]", peer, n.min, n.max)
	}
	n.locked = true
	n.version = peer
	return n.version, nil
}

// Version returns the frame version outbound writes must use: the negotiated
// version once locked, otherwise the local maximum (the initiator's natural
// offer). Thread-safe.
func (n *Negotiation) Version() uint8 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.version
}

// Accepts reports whether a frame version is inside this connection's
// accepted window. With the default window it mirrors IsSupportedVersion;
// an injected window (tests rehearsing the next bump) widens it per
// connection only.
func (n *Negotiation) Accepts(version uint8) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return version >= n.min && version <= n.max
}

// Message type constants (24 bits).
const (
	// ControlService (0x01xx)
	MsgRegisterRequest          = 0x010101
	MsgRegisterResponse         = 0x010102
	MsgHeartbeatRequest         = 0x010103
	MsgHeartbeatResponse        = 0x010104
	MsgRegisterCapabilitiesReq  = 0x010105
	MsgRegisterCapabilitiesResp = 0x010106

	// ClientService (0x02xx)
	MsgRegisterClientRequest   = 0x020101
	MsgRegisterClientResponse  = 0x020102
	MsgClientHeartbeatRequest  = 0x020103
	MsgClientHeartbeatResponse = 0x020104
	MsgListClientsRequest      = 0x020105
	MsgListClientsResponse     = 0x020106
	MsgGetTaskResultRequest    = 0x020107
	MsgGetTaskResultResponse   = 0x020108

	// InvokerService (0x03xx)
	MsgInvokeRequest      = 0x030101
	MsgInvokeResponse     = 0x030102
	MsgStartTaskRequest   = 0x030103
	MsgStartTaskResponse  = 0x030104
	MsgStreamTaskRequest  = 0x030105
	MsgTaskEvent          = 0x030106 // Stream event (not request/response)
	MsgCancelTaskRequest  = 0x030107
	MsgCancelTaskResponse = 0x030108

	// OpsService (0x04xx)
	MsgGetSystemInfoRequest   = 0x040101
	MsgGetSystemInfoResponse  = 0x040102
	MsgListProcessesRequest   = 0x040103
	MsgListProcessesResponse  = 0x040104
	MsgReportMetricsRequest   = 0x040105
	MsgReportMetricsResponse  = 0x040106
	MsgStreamMetricsRequest   = 0x040107
	MsgMetricEvent            = 0x040108 // Stream event
	MsgRestartProcessRequest  = 0x040109
	MsgRestartProcessResponse = 0x04010A
	MsgStopProcessRequest     = 0x04010B
	MsgStopProcessResponse    = 0x04010C
	MsgStartProcessRequest    = 0x04010D
	MsgStartProcessResponse   = 0x04010E
	MsgExecuteCommandRequest  = 0x04010F
	MsgExecuteCommandResponse = 0x040110
	// System services (platform-specific)
	MsgListServicesRequest      = 0x040111
	MsgListServicesResponse     = 0x040112
	MsgGetServiceStatusRequest  = 0x040113
	MsgGetServiceStatusResponse = 0x040114
	// Host cron jobs (Agent self-reply, reads crontab + /etc/cron.d + systemd timers)
	MsgListCronJobsRequest  = 0x040115
	MsgListCronJobsResponse = 0x040116
	// Supervisor event log download (Agent self-reply, reads local rotated logs from source)
	MsgGetSupervisorLogRequest  = 0x040117
	MsgGetSupervisorLogResponse = 0x040118
	// Capture rule-hit alert upload (capture-agent -> server; lands in alerts table)
	MsgAlertEventRequest  = 0x040119
	MsgAlertEventResponse = 0x04011A
	// Capture gate rules pull (capture-agent pulls game-scoped rules published by server)
	MsgCaptureConfigRequest  = 0x04011B
	MsgCaptureConfigResponse = 0x04011C
	// Probe/alert event stream upload (agent -> server one-way stream events, §11 decided 2):
	// v1 carries the two kinds probe.window/probe.detail (spec §13.1); later alert-type
	// events evolve on the same channel. Stream events take even numbers (same precedent as MsgMetricEvent 0x040108),
	// 0x04011D left empty to avoid parity semantics confusion.
	MsgAlertEvent = 0x04011E
	// Probe sampling policy pull (agent pulls game/env-level sampling policies published by server,
	// configsync pulls for hot update, review spec §13.3 C)
	MsgProbePolicyRequest  = 0x04011F
	MsgProbePolicyResponse = 0x040120
	// Probe db targets pull (R4: when server pulls by db_sources.owner_agent_id
	// derived db probe targets are dispatched to the owning agent; configsync pulls for hot update, no push channel)
	MsgProbeDBTargetsRequest  = 0x040121
	MsgProbeDBTargetsResponse = 0x040122
	// Managed process binary update (agent-supervisor-design §10.4 update status + fingerprint)
	MsgUpdateProcessRequest  = 0x040123
	MsgUpdateProcessResponse = 0x040124
	// Managed process schedule suspension (agent-supervisor-design §10.2 pause and resume)
	MsgSchedulePauseRequest  = 0x040125
	MsgSchedulePauseResponse = 0x040126

	// Devops session allowlist downlink (config_versions devops.allowlist;
	// agent-side pull via core/configsync, hot-swaps the session allowlist)
	MsgDevopsAllowlistConfigRequest  = 0x040127
	MsgDevopsAllowlistConfigResponse = 0x040128

	// Synthetics targets downlink (config_versions synthetics.targets;
	// agent-side pull via core/configsync, hot-swaps the target set)
	MsgSyntheticsTargetsConfigRequest  = 0x040129
	MsgSyntheticsTargetsConfigResponse = 0x04012A

	// OPS-006 batch config push: deliver a configuration file to an agent.
	MsgPushFileRequest  = 0x04012B
	MsgPushFileResponse = 0x04012C

	// Devops interactive session relay (AGENT-002): server-initiated session
	// control over the agent's Broker/Hub chain (open/input/resize/close) plus
	// the one-way output/end event stream back. Server -> agent requests ride
	// the business lane; the agent pushes DevopsSessionEvent frames up.
	MsgDevopsSessionOpenRequest    = 0x04012D
	MsgDevopsSessionOpenResponse   = 0x04012E
	MsgDevopsSessionInputRequest   = 0x04012F
	MsgDevopsSessionInputResponse  = 0x040130
	MsgDevopsSessionResizeRequest  = 0x040131
	MsgDevopsSessionResizeResponse = 0x040132
	MsgDevopsSessionCloseRequest   = 0x040133
	MsgDevopsSessionCloseResponse  = 0x040134
	MsgDevopsSessionEvent          = 0x040135

	// ProviderSessionService (0x05xx) - SDK <-> Agent provider session control
	MsgProviderConnectRequest    = 0x050101
	MsgProviderConnectResponse   = 0x050102
	MsgProviderHeartbeatRequest  = 0x050103
	MsgProviderHeartbeatResponse = 0x050104
	MsgProviderDrainRequest      = 0x050105
	MsgProviderDrainResponse     = 0x050106

	// ProviderDrainReasonUndrain is the undrain sentinel for ProviderDrainRequest.reason:
	// sent when ops revokes drain; the agent clears the draining flag based on it. Reusing a string field
	// instead of adding a proto field - the system protoc 3.21.12 produces broken gencode and no 34.x
	// is available, so proto stays unchanged; wire semantics see docs/architecture/sdk-wire-protocol.md §drain.
	ProviderDrainReasonUndrain = "__undrain__"

	// ClusterService (0x06xx) - server <-> server interconnect (HA multi-instance)
	MsgServerHelloRequest  = 0x060101 // server interconnect handshake (role declaration + epoch)
	MsgServerHelloResponse = 0x060102
	MsgForwardInvokeReq    = 0x060103 // forward invoke (hop limit + fencing)
	MsgForwardInvokeResp   = 0x060104
)

// PutMsgID encodes a 24-bit MsgID into buf in big-endian order.
func PutMsgID(buf []byte, msgID uint32) {
	buf[0] = byte(msgID >> 16)
	buf[1] = byte(msgID >> 8)
	buf[2] = byte(msgID)
}

// GetMsgID decodes a 24-bit MsgID from buf in big-endian order.
func GetMsgID(buf []byte) uint32 {
	return uint32(buf[0])<<16 | uint32(buf[1])<<8 | uint32(buf[2])
}

// IsRequest returns true if the MsgID indicates a request message.
func IsRequest(msgID uint32) bool {
	return msgID%2 == 1 && msgID != MsgTaskEvent && msgID != MsgMetricEvent && msgID != MsgAlertEvent
}

// IsResponse returns true if the MsgID indicates a response message.
func IsResponse(msgID uint32) bool {
	// TaskEvent, MetricEvent and AlertEvent are stream events, not responses
	return msgID%2 == 0 && msgID != MsgTaskEvent && msgID != MsgMetricEvent && msgID != MsgAlertEvent
}

// IsEvent returns true if the MsgID is a one-way event frame.
func IsEvent(msgID uint32) bool {
	return msgID == MsgTaskEvent || msgID == MsgMetricEvent || msgID == MsgAlertEvent ||
		msgID == MsgDevopsSessionEvent
}

// controlRequests is the explicit set of session/transport control requests.
// They must be classified by explicit membership rather than service-family
// byte prefixes: the cluster family (0x06xx) mixes control (ServerHello) with
// business (ForwardInvoke).
var controlRequests = map[uint32]struct{}{
	// Agent session control (0x01xx)
	MsgRegisterRequest:         {},
	MsgHeartbeatRequest:        {},
	MsgRegisterCapabilitiesReq: {},
	// Client session control (0x02xx)
	MsgRegisterClientRequest:  {},
	MsgClientHeartbeatRequest: {},
	// Provider session control (0x05xx), incl. drain
	MsgProviderConnectRequest:   {},
	MsgProviderHeartbeatRequest: {},
	MsgProviderDrainRequest:     {},
	// Cluster session control (0x06xx): hello only — ForwardInvoke is business
	MsgServerHelloRequest: {},
}

// IsControlRequest reports whether the MsgID is a session/transport control
// request. Control traffic gets a dedicated never-reject dispatch lane so that
// heartbeats, registration and drain stay reachable while the business lane is
// saturated (see docs/architecture/sdk-wire-protocol.md dual-lane).
func IsControlRequest(msgID uint32) bool {
	_, ok := controlRequests[msgID]
	return ok
}

// GetResponseMsgID returns the response MsgID for a given request MsgID.
func GetResponseMsgID(reqMsgID uint32) uint32 {
	return reqMsgID + 1
}

// ParseMessageFromBody parses a message from a body that contains the protocol header as a prefix.
// Body format: [8-byte header][actual data]
func ParseMessageFromBody(body []byte) (version uint8, msgID uint32, reqID uint32, data []byte, err error) {
	if len(body) < HeaderSize {
		err = fmt.Errorf("body too short for header: %d < %d", len(body), HeaderSize)
		return
	}

	version = body[0]
	msgID = GetMsgID(body[1:4])
	reqID = binary.BigEndian.Uint32(body[4:8])
	data = body[HeaderSize:]

	return
}

// NewMessageBody creates a body with protocol header prefix and data.
func NewMessageBody(msgID uint32, reqID uint32, data []byte) []byte {
	return NewMessageBodyWithVersion(Version1, msgID, reqID, data)
}

// NewMessageBodyWithVersion creates a body stamped with an explicit frame
// version — the per-connection negotiated version (AUD-101). Version 0 is
// not a valid wire version and is treated as Version1 to keep the historical
// single-version callers safe.
func NewMessageBodyWithVersion(version uint8, msgID uint32, reqID uint32, data []byte) []byte {
	totalLen := HeaderSize + len(data)
	if totalLen < HeaderSize || totalLen < len(data) || totalLen > math.MaxInt {
		// overflow, return nil
		return nil
	}
	if version == 0 {
		version = Version1
	}
	body := make([]byte, totalLen)
	body[0] = version
	PutMsgID(body[1:4], msgID)
	binary.BigEndian.PutUint32(body[4:8], reqID)
	copy(body[HeaderSize:], data)
	return body
}

// MsgIDString returns a human-readable string representation of the MsgID.
func MsgIDString(msgID uint32) string {
	switch msgID {
	case MsgRegisterRequest:
		return "RegisterRequest"
	case MsgRegisterResponse:
		return "RegisterResponse"
	case MsgHeartbeatRequest:
		return "HeartbeatRequest"
	case MsgHeartbeatResponse:
		return "HeartbeatResponse"
	case MsgRegisterCapabilitiesReq:
		return "RegisterCapabilitiesRequest"
	case MsgRegisterCapabilitiesResp:
		return "RegisterCapabilitiesResponse"
	case MsgRegisterClientRequest:
		return "RegisterClientRequest"
	case MsgRegisterClientResponse:
		return "RegisterClientResponse"
	case MsgClientHeartbeatRequest:
		return "ClientHeartbeatRequest"
	case MsgClientHeartbeatResponse:
		return "ClientHeartbeatResponse"
	case MsgListClientsRequest:
		return "ListClientsRequest"
	case MsgListClientsResponse:
		return "ListClientsResponse"
	case MsgGetTaskResultRequest:
		return "GetTaskResultRequest"
	case MsgGetTaskResultResponse:
		return "GetTaskResultResponse"
	case MsgInvokeRequest:
		return "InvokeRequest"
	case MsgInvokeResponse:
		return "InvokeResponse"
	case MsgStartTaskRequest:
		return "StartTaskRequest"
	case MsgStartTaskResponse:
		return "StartTaskResponse"
	case MsgStreamTaskRequest:
		return "StreamTaskRequest"
	case MsgTaskEvent:
		return "TaskEvent"
	case MsgCancelTaskRequest:
		return "CancelTaskRequest"
	case MsgCancelTaskResponse:
		return "CancelTaskResponse"
	case MsgGetSystemInfoRequest:
		return "GetSystemInfoRequest"
	case MsgGetSystemInfoResponse:
		return "GetSystemInfoResponse"
	case MsgListProcessesRequest:
		return "ListProcessesRequest"
	case MsgListProcessesResponse:
		return "ListProcessesResponse"
	case MsgReportMetricsRequest:
		return "ReportMetricsRequest"
	case MsgReportMetricsResponse:
		return "ReportMetricsResponse"
	case MsgStreamMetricsRequest:
		return "StreamMetricsRequest"
	case MsgMetricEvent:
		return "MetricEvent"
	case MsgRestartProcessRequest:
		return "RestartProcessRequest"
	case MsgRestartProcessResponse:
		return "RestartProcessResponse"
	case MsgStopProcessRequest:
		return "StopProcessRequest"
	case MsgStopProcessResponse:
		return "StopProcessResponse"
	case MsgStartProcessRequest:
		return "StartProcessRequest"
	case MsgStartProcessResponse:
		return "StartProcessResponse"
	case MsgExecuteCommandRequest:
		return "ExecuteCommandRequest"
	case MsgExecuteCommandResponse:
		return "ExecuteCommandResponse"
	case MsgUpdateProcessRequest:
		return "UpdateProcessRequest"
	case MsgUpdateProcessResponse:
		return "UpdateProcessResponse"
	case MsgSchedulePauseRequest:
		return "SchedulePauseRequest"
	case MsgSchedulePauseResponse:
		return "SchedulePauseResponse"
	case MsgListServicesRequest:
		return "ListServicesRequest"
	case MsgListServicesResponse:
		return "ListServicesResponse"
	case MsgGetServiceStatusRequest:
		return "GetServiceStatusRequest"
	case MsgGetServiceStatusResponse:
		return "GetServiceStatusResponse"
	case MsgProviderConnectRequest:
		return "ProviderConnectRequest"
	case MsgProviderConnectResponse:
		return "ProviderConnectResponse"
	case MsgProviderHeartbeatRequest:
		return "ProviderHeartbeatRequest"
	case MsgProviderHeartbeatResponse:
		return "ProviderHeartbeatResponse"
	case MsgProviderDrainRequest:
		return "ProviderDrainRequest"
	case MsgProviderDrainResponse:
		return "ProviderDrainResponse"
	case MsgGetSupervisorLogRequest:
		return "GetSupervisorLogRequest"
	case MsgGetSupervisorLogResponse:
		return "GetSupervisorLogResponse"
	case MsgAlertEventRequest:
		return "AlertEventRequest"
	case MsgAlertEventResponse:
		return "AlertEventResponse"
	case MsgCaptureConfigRequest:
		return "CaptureConfigRequest"
	case MsgCaptureConfigResponse:
		return "CaptureConfigResponse"
	case MsgProbePolicyRequest:
		return "ProbePolicyRequest"
	case MsgProbePolicyResponse:
		return "ProbePolicyResponse"
	case MsgProbeDBTargetsRequest:
		return "ProbeDBTargetsRequest"
	case MsgProbeDBTargetsResponse:
		return "ProbeDBTargetsResponse"
	case MsgDevopsAllowlistConfigRequest:
		return "DevopsAllowlistConfigRequest"
	case MsgDevopsAllowlistConfigResponse:
		return "DevopsAllowlistConfigResponse"
	case MsgSyntheticsTargetsConfigRequest:
		return "SyntheticsTargetsConfigRequest"
	case MsgSyntheticsTargetsConfigResponse:
		return "SyntheticsTargetsConfigResponse"
	case MsgPushFileRequest:
		return "PushFileRequest"
	case MsgPushFileResponse:
		return "PushFileResponse"
	case MsgDevopsSessionOpenRequest:
		return "DevopsSessionOpenRequest"
	case MsgDevopsSessionOpenResponse:
		return "DevopsSessionOpenResponse"
	case MsgDevopsSessionInputRequest:
		return "DevopsSessionInputRequest"
	case MsgDevopsSessionInputResponse:
		return "DevopsSessionInputResponse"
	case MsgDevopsSessionResizeRequest:
		return "DevopsSessionResizeRequest"
	case MsgDevopsSessionResizeResponse:
		return "DevopsSessionResizeResponse"
	case MsgDevopsSessionCloseRequest:
		return "DevopsSessionCloseRequest"
	case MsgDevopsSessionCloseResponse:
		return "DevopsSessionCloseResponse"
	case MsgDevopsSessionEvent:
		return "DevopsSessionEvent"
	case MsgAlertEvent:
		return "AlertEvent"
	default:
		return fmt.Sprintf("Unknown(0x%06X)", msgID)
	}
}
