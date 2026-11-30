package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	extensionsync "github.com/cuihairu/croupier/internal/core/extension/sync"

	"github.com/cuihairu/croupier/core/configsync"
	"github.com/cuihairu/croupier/internal/security/jwtutil"
)

// ExtensionSyncPuller is the extension sync puller: polling cadence, version skipping and error callbacks have moved up to
// core/configsync (agent-core K4); this type keeps only the business surface — the HTTP wire contract
// (docs/architecture/extensions-api-contract-baseline.md §3.4) and Apply hot-activation.
type ExtensionSyncPuller struct {
	baseURL string
	agentID string
	// token is the restricted machine identity token (ARCH-021): sent in the X-Croupier-Agent-Token
	// header, where the server validates identity and scope; empty = not carried (still rejected by the server with 401).
	token   string
	runtime *ExtensionRuntime
	puller  *configsync.Puller[*extensionsync.AgentSyncPayload]
}

// extensionSyncAPIResponse only unwraps the payload; the code/message fields in legacy responses
// were removed with the contract cleanup, and decode tolerates unknown keys, so they are not declared here.
type extensionSyncAPIResponse struct {
	Payload json.RawMessage `json:"payload"`
}

func NewExtensionSyncPuller(baseURL, agentID, token string, interval time.Duration, runtime *ExtensionRuntime) *ExtensionSyncPuller {
	p := &ExtensionSyncPuller{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		agentID: strings.TrimSpace(agentID),
		token:   strings.TrimSpace(token),
		runtime: runtime,
	}
	p.puller = configsync.New[*extensionsync.AgentSyncPayload](interval,
		func(ctx context.Context) (*configsync.Versioned[*extensionsync.AgentSyncPayload], error) {
			payload, err := p.fetch(ctx)
			if err != nil {
				return nil, err
			}
			if payload == nil {
				return nil, nil
			}
			return &configsync.Versioned[*extensionsync.AgentSyncPayload]{Version: payload.Version, Payload: payload}, nil
		},
		func(ctx context.Context, payload *extensionsync.AgentSyncPayload) error {
			// The only error paths of ApplyPayload are nil receiver / nil payload, both already
			// excluded by upstream checks, so the err branch is dead code.
			_, _ = p.runtime.ApplyPayload(payload)
			return nil
		},
	)
	return p
}

// Start begins polling (immediate round + periodic loop, exits on ctx cancellation). It no-ops when assembly is incomplete.
func (p *ExtensionSyncPuller) Start(ctx context.Context) {
	if p == nil || p.runtime == nil || p.baseURL == "" || p.agentID == "" {
		return
	}
	p.puller.Start(ctx)
}

// PullOnce performs one round of pulling and hot-activation; it returns whether a new version was actually applied this round, plus any error.
func (p *ExtensionSyncPuller) PullOnce(ctx context.Context) error {
	if p == nil || p.runtime == nil {
		return fmt.Errorf("extension sync puller not initialized")
	}
	_, err := p.puller.PullOnce(ctx)
	return err
}

func (p *ExtensionSyncPuller) fetch(ctx context.Context) (*extensionsync.AgentSyncPayload, error) {
	if p.baseURL == "" || p.agentID == "" {
		return nil, fmt.Errorf("extension sync puller not initialized")
	}
	url := fmt.Sprintf("%s/api/v1/agents/%s/extensions", p.baseURL, p.agentID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// ARCH-021: carry the restricted machine identity. The server validates identity + scope via the dedicated header (token
	// bound to agentID), separate from the admin Bearer JWT flow.
	if p.token != "" {
		req.Header.Set(jwtutil.MachineTokenHeader, p.token)
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("extension sync pull failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var wrapper extensionSyncAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&wrapper); err != nil {
		return nil, err
	}
	if len(wrapper.Payload) == 0 || string(wrapper.Payload) == "null" {
		return nil, nil
	}
	var payload extensionsync.AgentSyncPayload
	if err := json.Unmarshal(wrapper.Payload, &payload); err != nil {
		return nil, err
	}
	return &payload, nil
}
