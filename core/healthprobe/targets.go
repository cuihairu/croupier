package healthprobe

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// DefaultInterval default sampling interval (30s): same cadence as configsync polling and metrics reporting;
// built-in default fail=3 -> worst-case 90s window (explicit default in health review §13.3).
const DefaultInterval = 30 * time.Second

// Closed set of target declaration types.
const (
	TargetTypeHTTP     = "http"
	TargetTypeTCP      = "tcp"
	TargetTypeICMP     = "icmp"
	TargetTypeDB       = "db"
	TargetTypeProtocol = "protocol" // declarative private protocol (steps) or game protocol adapter (protocol)
)

// Closed set of external probe target categories: game = game-owned systems, third_party = external services/dependencies.
const (
	TargetCategoryGame       = "game"
	TargetCategoryThirdParty = "third_party"
)

// TargetConfig probe target declaration (an element of the agent's probe.targets[] config): declares only what to probe;
// semantics/failure thresholds/failure windows/metrics all reuse this package (one implementation per capability, zero external dependencies in the core).
// Config keys are lowerCamelCase (within the http/tcp domain; the db domain uses contract keys such as dsn).
type TargetConfig struct {
	Name             string        `json:"name" yaml:"name"`
	Type             string        `json:"type" yaml:"type"`                     // http | tcp | db | protocol
	Category         string        `json:"targetCategory" yaml:"targetCategory"` // game | third_party
	URL              string        `json:"url,omitempty" yaml:"url,omitempty"`
	Address          string        `json:"address,omitempty" yaml:"address,omitempty"`
	Count            int           `json:"count,omitempty" yaml:"count,omitempty"`
	DSN              string        `json:"dsn,omitempty" yaml:"dsn,omitempty"`
	Driver           string        `json:"driver,omitempty" yaml:"driver,omitempty"`
	Query            string        `json:"query,omitempty" yaml:"query,omitempty"`
	Timeout          time.Duration `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	Semantics        Semantics     `json:"semantics,omitempty" yaml:"semantics,omitempty"`
	Interval         time.Duration `json:"interval,omitempty" yaml:"interval,omitempty"`
	FailThreshold    int           `json:"failThreshold,omitempty" yaml:"failThreshold,omitempty"`
	RecoverThreshold int           `json:"recoverThreshold,omitempty" yaml:"recoverThreshold,omitempty"`

	// protocol type only: Steps = declarative private protocol handshake (§5.5.1 layer 2 zero-code onboarding);
	// Protocol = registered game protocol adapter name (layer 3, RegisterGameProtocol); the two are mutually exclusive.
	Steps    []StepSpec `json:"steps,omitempty" yaml:"steps,omitempty"`
	Protocol string     `json:"protocol,omitempty" yaml:"protocol,omitempty"`

	// ProtocolExpected protocol expectation declaration (trigger flag for §5.5.3 reachable-unverified):
	// this target should have protocol-level probing but currently only has http/tcp/db coverage -- the panel uses this
	// to mark the gray state "reachable != usable / no protocol probe". Pure declarative intent bit, a config fact,
	// not involved in any probe behavior or window decision (only executed Checks drive windows).
	ProtocolExpected bool `json:"protocolExpected,omitempty" yaml:"protocolExpected,omitempty"`
}

// EffectiveInterval returns the effective sampling interval: the explicit value wins, otherwise the global 30s default.
func (t TargetConfig) EffectiveInterval() time.Duration {
	if t.Interval > 0 {
		return t.Interval
	}
	return DefaultInterval
}

// NewChecker builds a Checker from a target declaration (the factory is centralized in this package -- agents must not assemble probes on their own).
func NewChecker(t TargetConfig) (Checker, error) {
	if t.Category != TargetCategoryGame && t.Category != TargetCategoryThirdParty {
		return nil, fmt.Errorf("target %q: targetCategory must be game|third_party", t.Name)
	}
	switch strings.ToLower(t.Type) {
	case TargetTypeHTTP:
		if strings.TrimSpace(t.URL) == "" {
			return nil, fmt.Errorf("target %q: http requires url", t.Name)
		}
		if _, err := url.Parse(t.URL); err != nil {
			return nil, fmt.Errorf("target %q: invalid url: %w", t.Name, err)
		}
		to := t.Timeout
		if to <= 0 {
			to = 5 * time.Second
		}
		return NewHTTPChecker(t.URL, to), nil
	case TargetTypeTCP:
		if strings.TrimSpace(t.Address) == "" {
			return nil, fmt.Errorf("target %q: tcp requires address", t.Name)
		}
		to := t.Timeout
		if to <= 0 {
			to = 2 * time.Second
		}
		return NewTCPChecker(t.Address, to), nil
	case TargetTypeICMP:
		if strings.TrimSpace(t.Address) == "" {
			return nil, fmt.Errorf("target %q: icmp requires address", t.Name)
		}
		to := t.Timeout
		if to <= 0 {
			to = 2 * time.Second
		}
		count := t.Count
		if count <= 0 {
			count = 1
		}
		return NewICMPChecker(t.Address, to, count), nil
	case TargetTypeDB:
		if strings.TrimSpace(t.DSN) == "" || strings.TrimSpace(t.Driver) == "" {
			return nil, fmt.Errorf("target %q: db requires dsn and driver", t.Name)
		}
		return &DBChecker{DSN: t.DSN, Driver: t.Driver, Timeout: t.Timeout, Query: t.Query}, nil
	case TargetTypeProtocol:
		if strings.TrimSpace(t.Address) == "" {
			return nil, fmt.Errorf("target %q: protocol requires address", t.Name)
		}
		if strings.TrimSpace(t.Protocol) != "" {
			if len(t.Steps) > 0 {
				return nil, fmt.Errorf("target %q: protocol and steps are mutually exclusive", t.Name)
			}
			maker, ok := lookupGameProtocol(t.Protocol)
			if !ok {
				return nil, fmt.Errorf("target %q: unknown game protocol %q (registered: %v)",
					t.Name, t.Protocol, RegisteredGameProtocols())
			}
			return maker(t)
		}
		if len(t.Steps) == 0 {
			return nil, fmt.Errorf("target %q: protocol requires steps or protocol", t.Name)
		}
		return NewProtocolChecker(t.Address, t.Steps, t.Timeout)
	default:
		return nil, fmt.Errorf("target %q: unknown type %q (want http|tcp|db|protocol)", t.Name, t.Type)
	}
}

// ProbeFromTarget builds a Probe from a target declaration (thresholds/semantics/interval use explicit values or defaults;
// the onWindow/onResult callbacks are optional -- upstream outlets for window events and failure details).
// The process type is not part of the factory: the PID is resolved at runtime by the supervisor and cannot be expressed in declarative config.
func ProbeFromTarget(t TargetConfig, scopeGame, scopeEnv string, onWindow WindowListener, onResult ResultListener) (*Probe, error) {
	chk, err := NewChecker(t)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(t.Name) == "" {
		return nil, fmt.Errorf("target name is required")
	}
	sem := t.Semantics
	if sem == "" {
		sem = SemanticsReadiness
	}
	opts := []Option{WithScope(scopeGame, scopeEnv), WithCategory(t.Category)}
	if onWindow != nil {
		opts = append(opts, OnWindow(onWindow))
	}
	if onResult != nil {
		opts = append(opts, OnResult(onResult))
	}
	if t.FailThreshold > 0 || t.RecoverThreshold > 0 {
		opts = append(opts, WithThresholds(t.FailThreshold, t.RecoverThreshold))
	}
	return New(t.Name, sem, chk, opts...), nil
}
