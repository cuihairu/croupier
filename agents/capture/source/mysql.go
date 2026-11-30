package source

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sync"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/go-mysql-org/go-mysql/mysql"
	"github.com/go-mysql-org/go-mysql/replication"
)

// MySQLConfig configures the MySQL/MariaDB binlog CDC connection. Prerequisites
// (design §3.3; a missing one makes the source error out): binlog_format=ROW,
// binlog_row_image=FULL (for before images), the REPLICATION SLAVE privilege,
// and a server_id that does not clash with the source instance or other
// subscribers.
type MySQLConfig struct {
	Host     string `yaml:"host" json:"host"`
	Port     uint16 `yaml:"port" json:"port"`
	User     string `yaml:"user" json:"user"`
	Password string `yaml:"password" json:"password"`
	ServerID uint32 `yaml:"serverId" json:"serverId"`
	// Flavor selects the source dialect (todo 4307): "mysql" | "mariadb",
	// defaulting to mysql. The differences that matter: GTID variables and
	// formats (mysql gtid_executed = UUID set / mariadb
	// gtid_current_pos = domain-server-seq) plus the go-mysql syncer/GTIDSet
	// flavor; ROW binlog event parsing is shared by the same library with no fork.
	Flavor string `yaml:"flavor" json:"flavor"`
	// Tables is the subscription whitelist ("db.table"; only item-related
	// tables are subscribed, controlling both noise and bandwidth).
	Tables map[string]bool `yaml:"tables" json:"tables"`

	// Probe overrides the GTID consistency probe in tests.
	Probe GTIDProbe `yaml:"-" json:"-"`

	// ExecSQL overrides the consistency-lock connection in tests.
	ExecSQL func(ctx context.Context, query string) (sql.Result, error) `yaml:"-" json:"-"`
}

// normalizeFlavor normalizes the dialect: an empty value falls back to mysql;
// unknown values error out (never silently run as mysql — a dialect mismatch
// fails as scrambled GTID state after connecting, so the earlier it surfaces
// the better).
func (c MySQLConfig) normalizeFlavor() (string, error) {
	switch c.Flavor {
	case "", "mysql":
		return "mysql", nil
	case "mariadb":
		return "mariadb", nil
	default:
		return "", fmt.Errorf("source: unknown mysql flavor %q (want \"mysql\" or \"mariadb\")", c.Flavor)
	}
}

// MySQLSource is the MySQL binlog change source (go-mysql replication, the
// same library lineage as canal). It resumes in GTID mode, advances the
// position at XID/Query transaction boundaries, and Bookmark() can snapshot at
// any time. Row events of one transaction are staged by GTID first, then
// released together at the commit boundary with sequence numbers and the
// end-of-transaction marker filled in, so the transaction-metadata capability
// can honestly be declared to the recovery gate.
type MySQLSource struct {
	cfg    MySQLConfig
	log    *slog.Logger
	probe  GTIDProbe // starting-point probe for an empty position (defaults to querying @@GLOBAL.gtid_executed)
	syncer *replication.BinlogSyncer

	execSQL func(ctx context.Context, query string) (sql.Result, error)

	gtidMu sync.Mutex
	gtid   string // current GTID set (snapshot source for Bookmark)
}

// NewMySQLSource builds a MySQL change source (no immediate connection; it is
// established on Open).
func NewMySQLSource(cfg MySQLConfig, log *slog.Logger) *MySQLSource {
	if log == nil {
		log = slog.Default()
	}
	if cfg.ExecSQL != nil || cfg.Probe != nil {
		source := &MySQLSource{cfg: cfg, log: log, probe: cfg.Probe, execSQL: cfg.ExecSQL}
		if source.probe == nil {
			source.probe = defaultGTIDProbe(cfg)
		}
		if source.execSQL == nil {
			source.execSQL = defaultSQLExecutor(cfg)
		}
		return source
	}
	return &MySQLSource{cfg: cfg, log: log, probe: defaultGTIDProbe(cfg), execSQL: defaultSQLExecutor(cfg)}
}

// MySQLCapabilities is this source's self-reported capability set (the MySQL
// log-subscription implementation surface of the connector profile §3 contract
// types; the data source registered with labels captureConnectorCapabilities,
// consumed by the capability-aware lint during server-side publish
// validation). Honest accounting: afterImage / resumableCheckpoint (position
// periodically persisted) are available; the XID/Query boundaries of one
// transaction are already converted into transaction IDs, contiguous sequence
// numbers, and end-of-transaction markers on the events, so
// transactionMetadata is available; beforeImage depends on the source's
// binlog_row_image=FULL and cannot be reliably detected by the agent, so it is
// conservatively declared false; snapshot is not implemented (historical
// backfill goes through a separate flow, with filtering per profile §4);
// pushdown is absent (the tables whitelist is agent-side code filtering, not
// source-side pushdown). MariaDB uses the same transaction-boundary claims;
// the GTID dialect differences do not change the recovery-capability
// conclusions.
func MySQLCapabilities() connector.Capabilities {
	return connector.Capabilities{
		AfterImage:          true,
		TransactionMetadata: true,
		ResumableCheckpoint: true,
	}
}

// Open establishes the binlog replication stream. With a valid bookmark it
// resumes from that GTID set (crash recovery); otherwise it probes the source's
// current starting point (gtid_executed — the "rescan from the earliest
// available point" degradation path for an invalid position, without replaying
// the full history of binlogs). The returned events have passed whitelist
// filtering.
func (s *MySQLSource) Open(ctx context.Context, bookmark Bookmark) (<-chan ChangeEvent, error) {
	flavor, err := s.cfg.normalizeFlavor()
	if err != nil {
		return nil, err
	}
	var gset mysql.GTIDSet
	if bookmark.Valid() {
		parsed, err := mysql.ParseGTIDSet(flavor, bookmark.Position)
		if err != nil {
			return nil, fmt.Errorf("source: parse %s bookmark %q: %w", flavor, bookmark.Position, err)
		}
		gset = parsed
	} else {
		pos, err := s.probe(ctx)
		if err != nil {
			return nil, fmt.Errorf("source: probe current %s position: %w", flavor, err)
		}
		parsed, err := mysql.ParseGTIDSet(flavor, pos)
		if err != nil {
			return nil, fmt.Errorf("source: parse probed %s gtid %q: %w", flavor, pos, err)
		}
		gset = parsed
		s.log.Info("mysql source: no valid bookmark, starting from current position", "flavor", flavor, "gtid", pos)
	}
	s.setGTID(gset.String())

	syncerCfg := replication.BinlogSyncerConfig{
		ServerID: s.cfg.ServerID,
		Flavor:   flavor,
		Host:     s.cfg.Host,
		Port:     s.cfg.Port,
		User:     s.cfg.User,
		Password: s.cfg.Password,
		// ParseTime: DATETIME/TIMESTAMP become time.Time (JSON RFC3339);
		// UseDecimal: DECIMAL becomes decimal.Decimal string semantics, never a
		// float that loses precision.
		ParseTime:            true,
		UseDecimal:           true,
		MaxReconnectAttempts: 10,
	}
	s.syncer = replication.NewBinlogSyncer(syncerCfg)
	streamer, err := s.syncer.StartSyncGTID(gset)
	if err != nil {
		s.syncer.Close()
		s.syncer = nil
		return nil, fmt.Errorf("source: start gtid sync: %w", err)
	}

	out := make(chan ChangeEvent, 64)
	go s.pump(ctx, streamer, out)
	return out, nil
}

// Bookmark snapshots the current position (the runner persists it to the Store
// periodically).
func (s *MySQLSource) Bookmark() Bookmark {
	s.gtidMu.Lock()
	defer s.gtidMu.Unlock()
	return Bookmark{Position: s.gtid}
}

// Close disconnects the replication stream (idempotent).
func (s *MySQLSource) Close() error {
	if s.syncer != nil {
		s.syncer.Close()
		s.syncer = nil
	}
	return nil
}

func (s *MySQLSource) setGTID(g string) {
	s.gtidMu.Lock()
	s.gtid = g
	s.gtidMu.Unlock()
}

func (s *MySQLSource) gtidSnapshot() string {
	s.gtidMu.Lock()
	defer s.gtidMu.Unlock()
	return s.gtid
}
