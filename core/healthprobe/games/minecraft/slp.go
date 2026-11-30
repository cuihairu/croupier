// Package minecraft is the layer 3 game protocol adapter: Minecraft Java Server List Ping (SLP).
//
// Implemented from the published protocol spec (wiki.vg "Server List Ping"), zero third-party
// code/data files (game-data-sources.md red line: PrismarineJS/minecraft-data is a protocol
// reference only, not vendored or distributed); stdlib only, core stays zero-external-dependency.
//
// SLP is a read-only status query: Handshake(state=1)->Status Request->Status Response(JSON),
// no login/encryption needed (online-mode's encryption chain lives in the Login flow, which SLP never
// touches -- this adapter can validate any Java server with zero accounts; the "awaiting real machine accounts" blocker only gates Login-level probes).
package minecraft

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	healthprobe "github.com/cuihairu/croupier/core/healthprobe"
)

const (
	// DefaultSLPTimeout timeout for a full handshake + status exchange (two-packet exchange; 5s matches the kernel's single-step default).
	DefaultSLPTimeout = 5 * time.Second
	// DefaultProtocolVersion client protocol version declared by the handshake (47=1.8.9). Servers
	// do not validate it for status requests (negotiation happens in the Login flow); vanilla/Paper
	// reply Status Response for any declared value -- some proxies may be strict, a known boundary.
	DefaultProtocolVersion = 47
	// DefaultPort Minecraft Java default port used when the address has no port.
	DefaultPort = 25565
	// maxStatusBytes length cap on the status response (favicon scenarios measure in KB; 2 MiB is a
	// generous cap guarding against abnormal servers turning the probe into a memory incident).
	maxStatusBytes = 2 << 20
)

// SLP status stream packet IDs (handshake/request/response all use 0x00;
// separate constants carry the protocol semantics).
const (
	slpPacketHandshake = 0x00 // handshake packet (nextState=1 enters status)
	slpPacketRequest   = 0x00 // Status Request (no payload)
	slpPacketResponse  = 0x00 // Status Response
)

// SLPChecker probes Minecraft Java via SLP: implements healthprobe.Checker + Detailing.
// One Check = new connection, full SLP flow, close (skeleton rule: no session reuse across Checks).
type SLPChecker struct {
	Address         string        // host:port; DefaultPort appended when missing
	Timeout         time.Duration // whole-exchange timeout; <=0 uses DefaultSLPTimeout
	ProtocolVersion int           // version declared by the handshake; <=0 uses DefaultProtocolVersion

	// dialer optional injection (tests; nil in production).
	dialer func(ctx context.Context, network, addr string) (net.Conn, error)

	mu      sync.Mutex
	lastRun map[string]string
}

// NewSLPChecker constructs a Minecraft SLP probe.
func NewSLPChecker(address string, timeout time.Duration) *SLPChecker {
	return &SLPChecker{Address: address, Timeout: timeout}
}

func init() {
	healthprobe.RegisterGameProtocol("minecraft", func(t healthprobe.TargetConfig) (healthprobe.Checker, error) {
		return NewSLPChecker(t.Address, t.Timeout), nil
	})
}

// Check implements healthprobe.Checker.
func (c *SLPChecker) Check(ctx context.Context) error {
	details := map[string]string{"probeType": "minecraft", "address": c.Address}
	defer func() {
		c.mu.Lock()
		c.lastRun = details
		c.mu.Unlock()
	}()

	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultSLPTimeout
	}
	conn, err := c.dialSLP(ctx, timeout)
	if err != nil {
		details["phase"] = "dial"
		return fmt.Errorf("minecraft slp: dial %s: %w", c.Address, err)
	}
	defer func() { _ = conn.Close() }()
	// The whole exchange shares one absolute deadline (two-packet exchange; no per-packet timing needed).
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		details["phase"] = "handshake"
		return fmt.Errorf("minecraft slp: handshake: set deadline: %w", err)
	}

	host, port, err := splitSLPAddress(c.Address)
	if err != nil {
		details["phase"] = "handshake"
		return fmt.Errorf("minecraft slp: handshake: %w", err)
	}
	hs := buildHandshakePacket(c.protocolVersion(), host, port)
	req := buildStatusRequestPacket()
	if _, err := conn.Write(append(hs, req...)); err != nil {
		details["phase"] = "handshake"
		return fmt.Errorf("minecraft slp: handshake: write: %w", err)
	}

	statusJSON, err := readStatusResponse(conn)
	if err != nil {
		details["phase"] = "status"
		return fmt.Errorf("minecraft slp: status: %w", err)
	}
	ver, players, err := parseStatus(statusJSON)
	if err != nil {
		details["phase"] = "status"
		return fmt.Errorf("minecraft slp: status: %w", err)
	}
	details["phase"] = "done"
	if ver.Name != "" {
		details["version"] = ver.Name
	}
	if ver.Protocol != 0 {
		details["serverProtocol"] = strconv.Itoa(ver.Protocol)
	}
	if players.Online > 0 || players.Max > 0 {
		details["players"] = fmt.Sprintf("%d/%d", players.Online, players.Max)
	}
	return nil
}

// Details implements healthprobe.Detailing: phase breakdown of the most recent Check.
func (c *SLPChecker) Details() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]string{"probeType": "minecraft", "address": c.Address}
	for k, v := range c.lastRun {
		out[k] = v
	}
	return out
}

// slpStatus version/player summary (only fields needed by the probe; no full protocol modeling).
type slpStatus struct {
	Name     string
	Protocol int
}
type slpPlayers struct {
	Online int
	Max    int
}

func (c *SLPChecker) protocolVersion() int {
	if c.ProtocolVersion > 0 {
		return c.ProtocolVersion
	}
	return DefaultProtocolVersion
}

func (c *SLPChecker) dialSLP(ctx context.Context, timeout time.Duration) (net.Conn, error) {
	addr, err := resolveSLPAddress(c.Address)
	if err != nil {
		return nil, err
	}
	dial := c.dialer
	if dial == nil {
		d := &net.Dialer{Timeout: timeout}
		dial = d.DialContext
	}
	return dial(ctx, "tcp", addr)
}

// resolveSLPAddress appends the default port; JoinHostPort auto-brackets bare IPv6.
func resolveSLPAddress(address string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", errors.New("address required")
	}
	if _, _, err := net.SplitHostPort(address); err == nil {
		return address, nil
	} else if isSplitAddrErr(err) {
		// Missing port (host) or bare IPv6 (::1) both get the default port appended to form a legal host:port.
		return net.JoinHostPort(address, strconv.Itoa(DefaultPort)), nil
	} else {
		return "", fmt.Errorf("invalid address %q: %w", address, err)
	}
}

func isSplitAddrErr(err error) bool {
	var ae *net.AddrError
	return errors.As(err, &ae) &&
		(ae.Err == "missing port in address" || ae.Err == "too many colons in address")
}

// splitSLPAddress splits out the host (no port) and port needed by the handshake packet.
func splitSLPAddress(address string) (string, int, error) {
	resolved, err := resolveSLPAddress(address)
	if err != nil {
		return "", 0, err
	}
	host, portStr, err := net.SplitHostPort(resolved)
	if err != nil {
		return "", 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return "", 0, fmt.Errorf("invalid port %q", portStr)
	}
	return host, port, nil
}

// appendVarInt appends a LEB128 varint (Minecraft protocol VarInt, <=5 bytes).
func appendVarInt(b []byte, v uint32) []byte {
	for {
		if v&^0x7F == 0 {
			return append(b, byte(v))
		}
		b = append(b, byte(v&0x7F)|0x80)
		v >>= 7
	}
}

// readVarInt reads a VarInt (<=5 bytes; longer is a bad packet).
func readVarInt(r *bytes.Reader) (uint32, error) {
	var result uint32
	for i := 0; i < 5; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return 0, fmt.Errorf("varint: %w", err)
		}
		result |= uint32(b&0x7F) << (7 * i)
		if b&0x80 == 0 {
			return result, nil
		}
	}
	return 0, errors.New("varint too long")
}

// slpFrame packet frame: VarInt(payload length) + payload; payload = VarInt(packet ID) + data.
func slpFrame(packetID byte, payload []byte) []byte {
	data := append([]byte{packetID}, payload...)
	frame := appendVarInt(nil, uint32(len(data)))
	return append(frame, data...)
}

// buildHandshakePacket builds the Handshake (state=1 status): VarInt protocol version,
// String server address (host without port), u16 big-endian port, VarInt nextState=1.
func buildHandshakePacket(protocolVersion int, host string, port int) []byte {
	var payload []byte
	payload = appendVarInt(payload, uint32(protocolVersion))
	payload = appendVarInt(payload, uint32(len(host)))
	payload = append(payload, host...)
	payload = append(payload, byte(port>>8), byte(port))
	payload = appendVarInt(payload, 1) // nextState: 1=status
	return slpFrame(slpPacketHandshake, payload)
}

// buildStatusRequestPacket builds the Status Request (status stream 0x00, no payload).
func buildStatusRequestPacket() []byte {
	return slpFrame(slpPacketRequest, nil)
}

// readStatusResponse reads a Status Response frame and extracts the JSON string (VarInt length prefix
// + VarInt packet ID + VarInt string length + UTF-8 JSON).
func readStatusResponse(conn net.Conn) ([]byte, error) {
	length, err := readConnVarInt(conn)
	if err != nil {
		return nil, fmt.Errorf("read length: %w", err)
	}
	if length == 0 || length > maxStatusBytes {
		return nil, fmt.Errorf("invalid frame length %d", length)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return nil, fmt.Errorf("read payload: %w", err)
	}
	r := bytes.NewReader(payload)
	id, err := readVarInt(r)
	if err != nil {
		return nil, fmt.Errorf("read packet id: %w", err)
	}
	if id != slpPacketResponse {
		return nil, fmt.Errorf("unexpected packet id 0x%x", id)
	}
	strLen, err := readVarInt(r)
	if err != nil {
		return nil, fmt.Errorf("read string length: %w", err)
	}
	if uint64(strLen) > uint64(r.Len()) {
		return nil, fmt.Errorf("string length %d exceeds payload %d", strLen, r.Len())
	}
	statusJSON := make([]byte, strLen)
	if _, err := io.ReadFull(r, statusJSON); err != nil {
		return nil, fmt.Errorf("read status json: %w", err)
	}
	return statusJSON, nil
}

func readConnVarInt(conn net.Conn) (uint32, error) {
	var result uint32
	one := make([]byte, 1)
	for i := 0; i < 5; i++ {
		if _, err := io.ReadFull(conn, one); err != nil {
			return 0, fmt.Errorf("varint: %w", err)
		}
		result |= uint32(one[0]&0x7F) << (7 * i)
		if one[0]&0x80 == 0 {
			return result, nil
		}
	}
	return 0, errors.New("varint too long")
}

// parseStatus parses Status JSON: the version key must exist (a hard requirement verified for SLP);
// players may be absent (some proxies omit it).
func parseStatus(statusJSON []byte) (slpStatus, slpPlayers, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(statusJSON, &raw); err != nil {
		return slpStatus{}, slpPlayers{}, fmt.Errorf("invalid json: %w", err)
	}
	verRaw, ok := raw["version"]
	if !ok {
		return slpStatus{}, slpPlayers{}, errors.New("response missing version")
	}
	var status slpStatus
	if err := json.Unmarshal(verRaw, &status); err != nil {
		return slpStatus{}, slpPlayers{}, fmt.Errorf("malformed version: %w", err)
	}
	var players slpPlayers
	if pRaw, ok := raw["players"]; ok {
		if err := json.Unmarshal(pRaw, &players); err != nil {
			// A players parse failure is not a failure: SLP validation is based on version.
			players = slpPlayers{}
		}
	}
	return status, players, nil
}
