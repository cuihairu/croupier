package source

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"sync"

	"github.com/cuihairu/croupier/agents/capture/connector"
)

// ProviderConnector wraps an existing Provider-style source in the unified SourceConnector contract.
// todo 4306 increment 4 "MySQL dual-form convergence": the runner consumes only the contract surface;
// the Provider form (in-process MySQLSource connection) is bridged here and never exposed upstream.
//
// Unlike MySQLConnector, which uses the DSNEnv credential channel (plaintext never enters
// the contract), this bridge serves legacy configs (host/port/user/password remain in YAML):
// credentials stay inside the source implementation, out of the contract and the logs.
type ProviderConnector struct {
	sourceType string
	log        *slog.Logger
	src        Provider
	cfg        connector.SourceConfig // retained at Open (SourceID is passed through to contract events)

	cpMu sync.Mutex
	cp   connector.Position
}

// NewProviderConnector builds a Provider-to-contract bridge connector (no connection is made;
// Provider.Open is triggered lazily on Poll).
func NewProviderConnector(src Provider, sourceType string, log *slog.Logger) *ProviderConnector {
	if log == nil {
		log = slog.Default()
	}
	return &ProviderConnector{sourceType: sourceType, log: log, src: src}
}

// Open is the contract handshake: Provider-style streams are created lazily by Poll, so this step only
// retains the config (DSNEnv is ignored - legacy credentials do not flow through env vars).
func (p *ProviderConnector) Open(_ context.Context, cfg connector.SourceConfig) error {
	p.cfg = cfg
	return nil
}

// Discover is unsupported for bridged sources (legacy sources have no information-schema ingestion path;
// metadata support comes with contract connectors - no silently empty result).
func (p *ProviderConnector) Discover(_ context.Context, _ connector.DiscoveryRequest) (*connector.DiscoveryResult, error) {
	return nil, fmt.Errorf("source: discovery unsupported for provider-bridged source %q", p.sourceType)
}

// Snapshot is explicitly rejected when unsupported (no silently empty stream).
func (p *ProviderConnector) Snapshot(_ context.Context, _ connector.SnapshotRequest) (<-chan connector.ChangeEvent, error) {
	return nil, connector.ErrUnsupportedSnapshot
}

// Poll resumes from req.From.Value (Provider-style positions are bare strings; kind is derived from the
// source type), translating events to the contract; when req.Tables is non-empty, a second whitelist filter applies.
func (p *ProviderConnector) Poll(ctx context.Context, req connector.PollRequest) (<-chan connector.ChangeEvent, error) {
	if p.src == nil {
		return nil, fmt.Errorf("source: no provider bridged")
	}
	events, err := p.src.Open(ctx, Bookmark{Position: req.From.Value})
	if err != nil {
		return nil, err
	}
	out := make(chan connector.ChangeEvent, 64)
	whitelist := map[string]bool{}
	for _, t := range req.Tables {
		whitelist[t] = true
	}
	go func() {
		defer close(out)
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					return
				}
				if len(whitelist) > 0 && !whitelist[ev.Database+"."+ev.Table] {
					continue
				}
				ce, err := bridgeEvent(p.cfg.SourceID, p.sourceType, ev)
				if err != nil {
					p.log.Error("bridge change event", "sourceType", p.sourceType, "error", err)
					return
				}
				select {
				case out <- ce:
				case <-ctx.Done():
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// AckCheckpoint records a consumer-confirmed position. Provider internals may
// advance earlier while events are buffered; only this value is resumable.
func (p *ProviderConnector) AckCheckpoint(_ context.Context, position connector.Position) error {
	if p.src == nil {
		return fmt.Errorf("source: no provider bridged")
	}
	if position.Kind != PositionKindOf(p.sourceType) || !position.Valid() {
		return fmt.Errorf("source: invalid %s checkpoint", p.sourceType)
	}
	p.cpMu.Lock()
	defer p.cpMu.Unlock()
	p.cp = position
	return nil
}

// Checkpoint returns the latest consumer-acknowledged position (kind by source type: mysql/mariadb=gtid,
// postgres=lsn). Before any ack it returns the zero position, so read-but-unconsumed positions are never persisted.
func (p *ProviderConnector) Checkpoint(context.Context) (connector.Position, error) {
	if p.src == nil {
		return connector.Position{}, fmt.Errorf("source: no provider bridged")
	}
	p.cpMu.Lock()
	defer p.cpMu.Unlock()
	return p.cp, nil
}

// Close disconnects the source stream (idempotent).
func (p *ProviderConnector) Close(_ context.Context) error {
	if p.src == nil {
		return nil
	}
	return p.src.Close()
}

// bridgeEvent maps the in-process form to the contract form losslessly: row images are keyed by position
// index (raw MySQL binlog ROW arrays, contract semantics ColumnsMapped=false), position kind comes from the
// source type, and operations are converted as a closed set (unknown operations fail explicitly, never mapped
// silently). An empty sourceID falls back to the source type (contract events require a non-empty identity).
func bridgeEvent(sourceID, sourceType string, ev ChangeEvent) (connector.ChangeEvent, error) {
	if sourceID == "" {
		sourceID = sourceType
	}
	op, err := connectorOperation(ev.Op)
	if err != nil {
		return connector.ChangeEvent{}, err
	}
	return connector.ChangeEvent{
		SourceID:      sourceID,
		SourceType:    sourceType,
		Database:      ev.Database,
		Table:         ev.Table,
		Operation:     op,
		Before:        positionImage(ev.BeforeJSON),
		After:         positionImage(ev.AfterJSON),
		ColumnsMapped: false, // raw binlog ROW indexes; column-name mapping comes with Discover ingestion
		Account:       ev.Account,
		TsUnixMs:      ev.TsUnixMs,
		Tx:            connector.TxInfo{ID: ev.TxID, Seq: ev.TxSeq, End: ev.TxEnd},
		Position:      connector.Position{Kind: PositionKindOf(sourceType), Value: ev.GTID},
	}, nil
}

// PositionKindOf returns the position kind for a source type (used when restoring checkpoints: the kind
// is determined by the source type; the position value itself carries no kind prefix).
func PositionKindOf(sourceType string) string {
	switch sourceType {
	case "postgres":
		return "lsn"
	case "mongodb":
		return "token"
	default:
		return "gtid"
	}
}

// connectorOperation converts source-layer operations to contract operations (closed-set mapping).
func connectorOperation(op Op) (connector.Operation, error) {
	switch op {
	case OpInsert:
		return connector.OpInsert, nil
	case OpUpdate:
		return connector.OpUpdate, nil
	case OpDelete:
		return connector.OpDelete, nil
	default:
		return "", fmt.Errorf("source: unknown change op %q", op)
	}
}

// positionImage converts a row-image JSON array into a map keyed by positional indexes ({"0","1",...}).
// Empty or invalid JSON returns nil (aligned with the source layer's nil semantics).
func positionImage(raw json.RawMessage) map[string]json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var vals []json.RawMessage
	if err := json.Unmarshal(raw, &vals); err != nil {
		return nil
	}
	m := make(map[string]json.RawMessage, len(vals))
	for i, v := range vals {
		m[strconv.Itoa(i)] = v
	}
	return m
}
