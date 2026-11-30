package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/cuihairu/croupier/core/transport/tcp"
	internaltcp "github.com/cuihairu/croupier/internal/transport/tcp"
	"github.com/cuihairu/croupier/pkg/protocol"
)

// helloRequest is the interconnect handshake message (JSON body of MsgServerHelloRequest).
type helloRequest struct {
	InstanceID string `json:"instanceId"`
	Epoch      uint64 `json:"epoch"`
	Role       string `json:"role"` // always "server"
}

type helloResponse struct {
	InstanceID string `json:"instanceId"`
	Epoch      uint64 `json:"epoch"`
}

// NewTCPDialer returns a dial function built on the transport/tcp base.
// The TLS config shares the CA with the Agent link (server-role certificate verification happens at the handshake layer).
func NewTCPDialer(cfg *tcp.Config) dialFunc {
	return func(ctx context.Context, addr string, self PeerInfo) (*peerConn, error) {
		dialCfg := *cfg
		dialCfg.Address = addr
		if dialCfg.ConnectTimeout <= 0 {
			dialCfg.ConnectTimeout = 5 * time.Second
		}
		if dialCfg.RecvTimeout <= 0 {
			dialCfg.RecvTimeout = 60 * time.Second
		}
		client, err := tcp.NewClient(&dialCfg)
		if err != nil {
			return nil, fmt.Errorf("dial peer: %w", err)
		}

		conn := &peerConn{
			addr: addr,
			send: func(ctx context.Context, msgID uint32, body []byte) ([]byte, error) {
				_, respBody, err := client.Call(ctx, msgID, body)
				return respBody, err
			},
			close: func() { _ = client.Close() },
		}

		// Handshake: declare the server role + own identity.
		hello, _ := json.Marshal(helloRequest{
			InstanceID: self.InstanceID, Epoch: self.Epoch, Role: "server",
		})
		_, respBody, err := client.Call(ctx, protocol.MsgServerHelloRequest, hello)
		if err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("peer hello: %w", err)
		}
		var resp helloResponse
		_ = json.Unmarshal(respBody, &resp)
		conn.epoch = resp.Epoch
		return conn, nil
	}
}

// ServeHelloHandler returns the MsgServerHelloRequest handler for the interconnect port:
// verify the handshake role must be server (an Agent certificate is rejected at the mTLS layer; this is the
// second line of defense at the application layer), record handshake completion on the connection session, and reply with own identity.
// Connections without a recorded handshake cannot forward (ARCH-003 rejects unhandshaked forwards).
func ServeHelloHandler(self PeerInfo, epoch uint64) func(ctx context.Context, body []byte) []byte {
	return func(ctx context.Context, body []byte) []byte {
		var req helloRequest
		if err := json.Unmarshal(body, &req); err != nil || req.Role != "server" {
			resp, _ := json.Marshal(helloResponse{})
			return resp
		}
		if session := internaltcp.ConnectionSessionFromContext(ctx); session != nil {
			session.Set(internaltcp.ConnectionHandshakeKey, true)
		}
		resp, _ := json.Marshal(helloResponse{InstanceID: self.InstanceID, Epoch: epoch})
		return resp
	}
}
