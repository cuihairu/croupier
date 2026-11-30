// Package config loads devops-agent configuration (structured like
// capture/config: minimal YAML read directly via gopkg.in/yaml.v3, not
// through viper; agents/* do not import the internal/ config stack).
// Names follow the repo config contract (lowerCamelCase); `devops.enabled`
// defaults to off (the session surface is off by default, so registration
// and rollout are unaffected; design agent-core §7.4).
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/cuihairu/croupier/core/agentscope"
	"github.com/cuihairu/croupier/core/otelrec"

	"gopkg.in/yaml.v3"
)

// OutboundTLS TLS for the upstream control channel (same shape as capture
// OutboundTLS — each agent's config is self-contained, no cross-agent
// imports).
type OutboundTLS struct {
	Enabled            bool   `yaml:"enabled" json:"enabled"`
	CertFile           string `yaml:"certFile" json:"certFile"`
	KeyFile            string `yaml:"keyFile" json:"keyFile"`
	CAFile             string `yaml:"caFile" json:"caFile"`
	ServerName         string `yaml:"serverName" json:"serverName"`
	InsecureSkipVerify bool   `yaml:"insecureSkipVerify" json:"insecureSkipVerify"`
}

// Agent process identity and upstream address.
type Agent struct {
	// ID unique agent id used for registration (required).
	ID string `yaml:"id" json:"id"`
	// ServerAddr upstream control-plane address host:port (required;
	// tcp:// prefix may be omitted).
	ServerAddr string `yaml:"serverAddr" json:"serverAddr"`
	// GameID game-domain tag (required, carried in registration; the
	// dashboard filters by it).
	GameID string `yaml:"gameId" json:"gameId"`
	// Env logical environment tag (required).
	Env string `yaml:"env" json:"env"`
	// HeartbeatFile path to the supervisable heartbeat tick file (the
	// supervisor samples its mtime).
	HeartbeatFile string `yaml:"heartbeatFile" json:"heartbeatFile"`
}

// AllowHost allowlist entry: host + explicit closed sets of ports and
// protocols (§7.6 "allowlisted hosts/ports only"). Ports and protocols
// must both be listed explicitly — an empty list is treated as a config
// error and the agent refuses to start; no implicit wildcards (the default
// open surface of a bastion-host allowlist should be as small as
// possible). The JSON shape of host/ports/protocols matches the YAML
// (same json tags), making it the unified payload for configsync delivery
// (config_versions devops.allowlist) and dashboard publishing.
type AllowHost struct {
	// Host exact hostname or IP (case-insensitive; no CIDR/wildcards,
	// evaluated in a separate batch).
	Host string `yaml:"host" json:"host"`
	// Ports ports allowed for connection (explicit closed set).
	Ports []int `yaml:"ports" json:"ports"`
	// Protocols allowed protocols (ssh/rdp/vnc closed set).
	Protocols []string `yaml:"protocols" json:"protocols"`
}

// SSH SSH channel credentials and host fingerprint policy (fully required
// when devops.enabled=true — missing credentials or an undeclared host
// fingerprint policy means the session surface does not start; it never
// silently degrades into an unauthenticated / unverified channel).
type SSH struct {
	// User SSH login user (required; all allowlisted targets share one
	// identity, per-target differences to be refined by host in a later
	// batch).
	User string `yaml:"user" json:"user"`
	// PrivateKeyFile path to the private-key PEM file (at least one of this
	// or passwordFile must be set).
	PrivateKeyFile string `yaml:"privateKeyFile" json:"privateKeyFile"`
	// PasswordFile password file path (first line is the password; at least
	// one of this or privateKeyFile must be set; the password never enters
	// YAML or logs, same file-based discipline as dsnEnv).
	PasswordFile string `yaml:"passwordFile" json:"passwordFile"`
	// KnownHostsFile OpenSSH known_hosts file (the fixed trust anchor for
	// host keys; exactly one of this or insecureHostKey must be declared
	// explicitly, with both empty by default = refuse to start).
	KnownHostsFile string `yaml:"knownHostsFile" json:"knownHostsFile"`
	// InsecureHostKey skips host key verification (a test escape hatch
	// beyond TOFU; must be false in production; startup logs call it out
	// explicitly when enabled).
	InsecureHostKey bool `yaml:"insecureHostKey" json:"insecureHostKey"`
	// ConnectTimeoutMs TCP + handshake timeout in milliseconds (0 =
	// default 10s).
	ConnectTimeoutMs int `yaml:"connectTimeoutMs" json:"connectTimeoutMs"`
}

// Devops session-surface configuration.
type Devops struct {
	// Enabled master switch for the session surface, default false
	// (registration and rollout unaffected; visible on the dashboard).
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Allowlist host allowlist that may be connected to (required non-empty
	// when enabled=true; an empty list = deny all, which is a
	// misconfiguration — better not to start the process). Once configsync
	// delivery (devops.allowlist) takes effect it replaces this block
	// entirely; the file config is the fallback when there is no control
	// plane / nothing published.
	Allowlist []AllowHost `yaml:"allowlist" json:"allowlist"`
	// SessionDir session archive directory (session start/end metadata
	// JSONL + asciicast content replay).
	SessionDir string `yaml:"sessionDir" json:"sessionDir"`
	// ExeclogDir audit file directory (execlog as local source of truth,
	// the audit-first prerequisite).
	ExeclogDir string `yaml:"execlogDir" json:"execlogDir"`
	// SSH SSH channel credentials and host fingerprint policy (fully
	// required when enabled=true).
	SSH SSH `yaml:"ssh" json:"ssh"`
	// GuacdAddr guacd (Guacamole protocol gateway) address — reserved
	// field; the RDP/VNC channels are a separate batch (agent-core §7.5).
	GuacdAddr string `yaml:"guacdAddr" json:"guacdAddr"`
}

// Config full devops-agent configuration.
type Config struct {
	Agent       Agent                   `yaml:"agent" json:"agent"`
	OutboundTLS OutboundTLS             `yaml:"outboundTLS" json:"outboundTLS"`
	Devops      Devops                  `yaml:"devops" json:"devops"`
	Telemetry   otelrec.TelemetryConfig `yaml:"telemetry" json:"telemetry"`
}

// Load reads and validates the YAML config.
func Load(path string) (Config, error) {
	var cfg Config
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Validate required-field and value validation (missing
// id/serverAddr/gameId/env errors out immediately — better not to start
// the process).
func (c Config) Validate() error {
	// The four registration identity fields go through the shared validation
	// rules (core/agentscope: whitespace-only is rejected, errors reported
	// in declaration order).
	if err := agentscope.Identity(c.Agent.ID, c.Agent.ServerAddr, c.Agent.GameID, c.Agent.Env); err != nil {
		return err
	}
	if c.Devops.Enabled {
		if err := ValidateAllowlist(c.Devops.Allowlist); err != nil {
			return err
		}
		if err := c.Devops.SSH.validate(); err != nil {
			return err
		}
	}
	return nil
}

// ValidateAllowlist full validation of allowlist entries (file config,
// configsync-delivered apply, and dashboard publish preflight all share
// the same validation truth — any invalid entry rejects the whole set, no
// partial swap).
func ValidateAllowlist(entries []AllowHost) error {
	if len(entries) == 0 {
		return fmt.Errorf("devops.allowlist must not be empty")
	}
	for i, h := range entries {
		if h.Host == "" {
			return fmt.Errorf("devops.allowlist[%d].host is required", i)
		}
		if len(h.Ports) == 0 {
			return fmt.Errorf("devops.allowlist[%d].ports must not be empty", i)
		}
		for _, p := range h.Ports {
			if p <= 0 || p > 65535 {
				return fmt.Errorf("devops.allowlist[%d].ports: invalid port %d", i, p)
			}
		}
		if len(h.Protocols) == 0 {
			return fmt.Errorf("devops.allowlist[%d].protocols must not be empty", i)
		}
		for _, proto := range h.Protocols {
			if proto != "ssh" && proto != "rdp" && proto != "vnc" {
				return fmt.Errorf("devops.allowlist[%d].protocols: unknown protocol %q", i, proto)
			}
		}
	}
	return nil
}

// ParseAllowlistJSON parses the allowlist payload delivered by configsync
// (the dashboard publish and the agent apply share the same parsing
// truth; unknown fields are rejected to prevent a typo'd key from failing
// silently).
func ParseAllowlistJSON(data []byte) ([]AllowHost, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var entries []AllowHost
	if err := dec.Decode(&entries); err != nil {
		return nil, fmt.Errorf("parse allowlist json: %w", err)
	}
	return entries, nil
}

// validate SSH channel credential and host fingerprint policy validation
// (the credential face of the audit-first discipline: missing user /
// missing credentials / missing fingerprint policy all refuse to start,
// no silent degradation).
func (s SSH) validate() error {
	if strings.TrimSpace(s.User) == "" {
		return fmt.Errorf("devops.ssh.user is required when devops.enabled is true")
	}
	if s.PrivateKeyFile == "" && s.PasswordFile == "" {
		return fmt.Errorf("devops.ssh requires privateKeyFile or passwordFile")
	}
	if !s.InsecureHostKey && s.KnownHostsFile == "" {
		return fmt.Errorf("devops.ssh requires knownHostsFile or explicit insecureHostKey (fail-closed: no host key policy = refuse)")
	}
	return nil
}

// SessionDir session archive directory (default data/devops/sessions).
func (c Config) SessionDir() string {
	if c.Devops.SessionDir != "" {
		return c.Devops.SessionDir
	}
	return "data/devops/sessions"
}

// ExeclogDir audit file directory (default data/devops/execlog).
func (c Config) ExeclogDir() string {
	if c.Devops.ExeclogDir != "" {
		return c.Devops.ExeclogDir
	}
	return "data/devops/execlog"
}
