package config

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// ControlConfig configures the control server (control plane).
type ControlConfig struct {
	// Transport selects the control-plane transport implementation.
	// Only "tcp" is supported (legacy transport/IPC removed).
	Transport string `json:"transport,omitempty" yaml:"transport,omitempty"`

	// ControlService listen address (default :19090, used by SDK/Agent connections)
	// Format: ":port" or "host:port", e.g. ":19090" or "0.0.0.0:19090"
	Addr string `json:"addr" yaml:"addr"`

	// IPC address is deprecated (kept for config compatibility, no longer used)
	// Legacy transport/IPC transport has been removed; all connections now use TCP
	IPCAddr string `json:"ipcAddr,omitempty" yaml:"ipcAddr,omitempty"`

	// TLS certificate config. TLS is enabled when Cert and Key are set
	Cert string `json:"cert,omitempty" yaml:"cert,omitempty"`
	Key  string `json:"key,omitempty" yaml:"key,omitempty"`
	CA   string `json:"ca,omitempty" yaml:"ca,omitempty"` // Optional CA certificate for client verification

	// RequireAuth (AUD-040): tightens agent registration credentials. true requires
	// mTLS on the listener (ca + cert/key) or startup is refused (fail-closed), and
	// peers must present a verified client cert. false (default) keeps legacy deployments
	// working (insecure startup allowed, with a WARN about missing hardening).
	RequireAuth bool `json:"requireAuth,omitempty" yaml:"requireAuth,omitempty"`

	// AllowedGameEnvs (AUD-040 game/env authorization): whitelist of scopes agents may declare at registration.
	// When non-empty, declared (game_id, env) must match; empty = unrestricted (legacy compatibility).
	AllowedGameEnvs []GameEnvScope `json:"allowedGameEnvs,omitempty" yaml:"allowedGameEnvs,omitempty"`
}

// GameEnvScope is an entry in the agent registration scope whitelist (AUD-040, lowerCamelCase contract).
type GameEnvScope struct {
	GameID string `json:"gameId,omitempty" yaml:"gameId,omitempty"`
	Env    string `json:"env,omitempty" yaml:"env,omitempty"`
}

func (c *ControlConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain ControlConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		Transport string `yaml:"Transport,omitempty"`
		Addr      string `yaml:"Addr,omitempty"`
		IPCAddr   string `yaml:"IPCAddr,omitempty"`
		Cert      string `yaml:"Cert,omitempty"`
		Key       string `yaml:"Key,omitempty"`
		CA        string `yaml:"CA,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if decoded.Transport == "" {
		decoded.Transport = compat.Transport
	}
	if decoded.Addr == "" {
		decoded.Addr = compat.Addr
	}
	if decoded.IPCAddr == "" {
		decoded.IPCAddr = compat.IPCAddr
	}
	if decoded.Cert == "" {
		decoded.Cert = compat.Cert
	}
	if decoded.Key == "" {
		decoded.Key = compat.Key
	}
	if decoded.CA == "" {
		decoded.CA = compat.CA
	}
	*c = ControlConfig(decoded)
	return nil
}

// ServerConfig configures the HTTP server
type ServerConfig struct {
	Host     string `json:"host" yaml:"host"`
	Port     int    `json:"port" yaml:"port"`
	Mode     string `json:"mode" yaml:"mode"`       // dev | test | prod
	Timeout  int64  `json:"timeout" yaml:"timeout"` // milliseconds
	MaxConns int    `json:"maxConns" yaml:"maxConns"`
}

func (c *ServerConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain ServerConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		Host     string `yaml:"Host,omitempty"`
		Port     int    `yaml:"Port,omitempty"`
		Mode     string `yaml:"Mode,omitempty"`
		Timeout  int64  `yaml:"Timeout,omitempty"`
		MaxConns int    `yaml:"MaxConns,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if decoded.Host == "" {
		decoded.Host = compat.Host
	}
	if decoded.Port == 0 {
		decoded.Port = compat.Port
	}
	if decoded.Mode == "" {
		decoded.Mode = compat.Mode
	}
	if decoded.Timeout == 0 {
		decoded.Timeout = compat.Timeout
	}
	if decoded.MaxConns == 0 {
		decoded.MaxConns = compat.MaxConns
	}
	*c = ServerConfig(decoded)
	return nil
}

// DatabaseConfig configures the database connection
type DatabaseConfig struct {
	Driver     string `json:"driver,omitempty" yaml:"driver,omitempty"`
	DataSource string `json:"dataSource,omitempty" yaml:"dataSource,omitempty"`
	// MultiGame enables the database-per-game architecture. When true, the
	// DataSource is treated as the meta database (croupier_meta) and each
	// (game_id, env) pair gets its own physical database. When false (the
	// default for backward compatibility in dev), all data lives in the single
	// configured database with game_id columns providing row-level isolation.
	MultiGame bool `json:"multiGame,omitempty" yaml:"multiGame,omitempty"`
	// GameDBPrefix overrides the default "game_" prefix used when deriving a
	// physical database name from a game scope. When empty, DefaultGameDBName
	// in internal/db/router is used ("game_<gameID>_<env>").
	GameDBPrefix string `json:"gameDbPrefix,omitempty" yaml:"gameDbPrefix,omitempty"`
}

func (c *DatabaseConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain DatabaseConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		Driver     string `yaml:"Driver,omitempty"`
		DataSource string `yaml:"DataSource,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if decoded.Driver == "" {
		decoded.Driver = compat.Driver
	}
	if decoded.DataSource == "" {
		decoded.DataSource = compat.DataSource
	}
	*c = DatabaseConfig(decoded)
	return nil
}

type RegistryConfig struct {
	AssignmentsPath      string `json:"assignmentsPath,omitempty" yaml:"assignmentsPath,omitempty"`
	AnalyticsFiltersPath string `json:"analyticsFiltersPath,omitempty" yaml:"analyticsFiltersPath,omitempty"`
	RateLimitsPath       string `json:"rateLimitsPath,omitempty" yaml:"rateLimitsPath,omitempty"`
	// EconomyCurrenciesPath locates the economy currency registry document
	// (DATA-034, docs/design/economy-events-contract.md §4.1): per (game, env)
	// declared currency codes. Empty falls back to <schemas.dir>/economy_currencies.json.
	EconomyCurrenciesPath string `json:"economyCurrenciesPath,omitempty" yaml:"economyCurrenciesPath,omitempty"`
	// SDKVersionMinimums sets the minimum SDK version registrable per language
	// (language -> semver, e.g. go: "0.2.0"); providers reporting lower versions
	// skip exclusive function registration (warn only). Keys are case-insensitive;
	// unconfigured languages use the sliding high-water mark; invalid values ignored.
	SDKVersionMinimums map[string]string `json:"sdkVersionMinimums,omitempty" yaml:"sdkVersionMinimums,omitempty"`
}

// ClusterConfig configures multi-instance server HA (docs/architecture/server-ha-multi-instance.md).
// enabled=false (default) means full single-instance behavior; interconnect and membership are off.
// Member discovery uses shared storage (database/cache): no seeds, no static peers;
// the only required field is advertiseAddr (tells peers how to reach this instance).
type ClusterConfig struct {
	Enabled       bool   `json:"enabled" yaml:"enabled"`
	InstanceID    string `json:"instanceId,omitempty" yaml:"instanceId,omitempty"`
	AdvertiseAddr string `json:"advertiseAddr,omitempty" yaml:"advertiseAddr,omitempty"`
	// InterconnectAddr is the interconnect listen address (default advertiseAddr).
	InterconnectAddr string `json:"interconnectAddr,omitempty" yaml:"interconnectAddr,omitempty"`
	// HeartbeatInterval is the member lease renewal interval (default 5s).
	HeartbeatInterval string `json:"heartbeatInterval,omitempty" yaml:"heartbeatInterval,omitempty"`
	// LeaseTTL is the member lease TTL (default 15s, recommended 3x heartbeat).
	LeaseTTL string `json:"leaseTtl,omitempty" yaml:"leaseTtl,omitempty"`
	// OwnerTTL is the agent ownership record lifetime (default 3m, renewed by agent heartbeat).
	OwnerTTL string `json:"ownerTtl,omitempty" yaml:"ownerTtl,omitempty"`
	// LbPrometheusUrl is the LB monitoring source (Prometheus API, e.g.
	// http://prometheus:9090); empty hides /ops/lb (docs/operations/
	// load-balancing.md, "LB monitoring"); env override CROUPIER_LB_PROMETHEUS_URL
	// applies.
	LbPrometheusUrl string `json:"lbPrometheusUrl,omitempty" yaml:"lbPrometheusUrl,omitempty"`
	// PeerPollInterval is the peer discovery poll interval (default 10s).
	PeerPollInterval string `json:"peerPollInterval,omitempty" yaml:"peerPollInterval,omitempty"`
	// InsecureSkipTLS skips interconnect TLS verification (dev only).
	InsecureSkipTLS bool `json:"insecureSkipTls,omitempty" yaml:"insecureSkipTls,omitempty"`
	// InterconnectTLS is the dedicated interconnect cert surface (ARCH-003):
	// cert/key provide this instance's server cert (dual EKU = server role), ca
	// provides peers' chain. All three set and no insecureSkipTls means mTLS.
	// Since CR-FIX-03 (P0-3), cluster-enabled with incomplete certs or
	// insecureSkipTls=true is refused at startup (fail-closed); only
	// AllowPlaintextInterconnect=true allows intranet plaintext (degradation recorded).
	InterconnectTLS TLSClientConfig `json:"interconnectTls,omitempty" yaml:"interconnectTls,omitempty"`
	// AllowPlaintextInterconnect is an explicit confirmation (CR-FIX-03): when a
	// cluster is enabled with certs missing/verification skipped, only true permits
	// plaintext interconnect startup (degradation recorded); false = fail-closed.
	AllowPlaintextInterconnect bool `json:"allowPlaintextInterconnect,omitempty" yaml:"allowPlaintextInterconnect,omitempty"`
	// AllowStandaloneDegrade explicitly permits standalone degradation (ARCH-004):
	// when an enabled cluster lacks coordination DB/member registration/interconnect
	// listener, the default keeps "require cluster" semantics (readiness 503) until
	// restart; only true allows single-instance degraded mode (visible via /healthz).
	AllowStandaloneDegrade bool `json:"allowStandaloneDegrade,omitempty" yaml:"allowStandaloneDegrade,omitempty"`
	// Store selects the coordination store: db (default, shared relational DB) | redis.
	// Single-instance deployments (enabled: false) have no coordination surface.
	Store string `json:"store,omitempty" yaml:"store,omitempty"`
	// RedisAddr only applies to store: redis; empty falls back to the cache section's redis config.
	RedisAddr     string `json:"redisAddr,omitempty" yaml:"redisAddr,omitempty"`
	RedisPassword string `json:"redisPassword,omitempty" yaml:"redisPassword,omitempty"`
	RedisDB       int    `json:"redisDb,omitempty" yaml:"redisDb,omitempty"`
}

func (c *RegistryConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain RegistryConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		AssignmentsPath      string `yaml:"AssignmentsPath,omitempty"`
		AnalyticsFiltersPath string `yaml:"AnalyticsFiltersPath,omitempty"`
		RateLimitsPath       string `yaml:"RateLimitsPath,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if decoded.AssignmentsPath == "" {
		decoded.AssignmentsPath = compat.AssignmentsPath
	}
	if decoded.AnalyticsFiltersPath == "" {
		decoded.AnalyticsFiltersPath = compat.AnalyticsFiltersPath
	}
	if decoded.RateLimitsPath == "" {
		decoded.RateLimitsPath = compat.RateLimitsPath
	}
	*c = RegistryConfig(decoded)
	return nil
}

// InterconnectTLSComplete reports whether the dedicated interconnect mTLS
// certificate surface is fully configured and not skipped (CR-FIX-03).
func (c *ClusterConfig) InterconnectTLSComplete() bool {
	return c.InterconnectTLS.EffectiveEnabled() &&
		!c.InsecureSkipTLS &&
		!c.InterconnectTLS.InsecureSkipVerify &&
		c.InterconnectTLS.CertFile != "" &&
		c.InterconnectTLS.KeyFile != "" &&
		c.InterconnectTLS.CAFile != ""
}

// ValidateInterconnectTLS implements CR-FIX-03 (P0-3) fail-closed: when the
// cluster is enabled but the interconnect certificate surface is incomplete or
// TLS verification is skipped, startup must be refused with a clear reason
// unless the operator explicitly confirms plaintext via
// AllowPlaintextInterconnect. This closes the silent plaintext fallback that
// previously left the mesh on an unauthenticated intranet path. Returns nil
// when the cluster is disabled, TLS is complete, or plaintext is explicitly
// allowed.
func (c *ClusterConfig) ValidateInterconnectTLS() error {
	if !c.Enabled {
		return nil
	}
	if c.InterconnectTLSComplete() {
		return nil
	}
	if c.AllowPlaintextInterconnect {
		return nil
	}
	var causes []string
	if !c.InterconnectTLS.EffectiveEnabled() {
		causes = append(causes, "interconnectTls.enabled=false")
	} else {
		var missing []string
		if c.InterconnectTLS.CertFile == "" {
			missing = append(missing, "certFile")
		}
		if c.InterconnectTLS.KeyFile == "" {
			missing = append(missing, "keyFile")
		}
		if c.InterconnectTLS.CAFile == "" {
			missing = append(missing, "caFile")
		}
		if len(missing) > 0 {
			causes = append(causes, "missing "+strings.Join(missing, "/"))
		}
	}
	if c.InsecureSkipTLS {
		causes = append(causes, "insecureSkipTls=true")
	}
	if c.InterconnectTLS.InsecureSkipVerify {
		causes = append(causes, "interconnectTls.insecureSkipVerify=true")
	}
	return fmt.Errorf("cluster.enabled=true but interconnect mTLS is not usable (%s); set cluster.allowPlaintextInterconnect=true only on a trusted isolated intranet to run plaintext (degraded), or configure the certificate surface for mTLS", strings.Join(causes, ", "))
}

// ValidateControlRequireAuth implements AUD-040 fail-closed for the agent
// control plane: RequireAuth=true demands a usable mTLS surface (cert/key plus
// a CA that verifies client certificates), otherwise the operator asked for
// authenticated registrations on a listener that cannot enforce them. Called
// at startup alongside ValidateInterconnectTLS so the misconfiguration is
// reported as a config error instead of a silently-absent listener.
func (c *ControlConfig) ValidateControlRequireAuth() error {
	if !c.RequireAuth {
		return nil
	}
	var missing []string
	if c.Cert == "" {
		missing = append(missing, "cert")
	}
	if c.Key == "" {
		missing = append(missing, "key")
	}
	if c.CA == "" {
		missing = append(missing, "ca")
	}
	if len(missing) > 0 {
		return fmt.Errorf("control.requireAuth=true but mTLS surface is incomplete (missing %s); configure control.cert/control.key/control.ca so agent registrations carry a verified client certificate", strings.Join(missing, "/"))
	}
	return nil
}
