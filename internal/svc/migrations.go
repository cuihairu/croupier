package svc

import (
	"fmt"

	"github.com/pressly/goose/v3"
)

// This file turns the legacy compensation hooks (see
// docs/architecture/database-migration-strategy.md, phase 3) into numbered
// goose Go migrations. They reuse the exact same implementations as the
// baseline bridge in internal/model so the two paths can never drift.
//
// Version layout:
//   0001 (SQL)  baseline marker
//   0002 (Go)   functions openapi column backfill
//   0003 (Go)   legacy table/index/column cleanup
//   0004 (Go)   varchar→int enum column conversion
//   0005 (Go)   game-support context columns (docs/research/game-support-systems.md)
//   0006 (Go)   bug tracker baseline table (docs/research/bug-tracking-design.md)
//   0007 (Go)   tool registry baseline table (docs/research/tool-registry-design.md)
//   0008 (Go)   game release baseline table (docs/research/release-management-design.md)
//   0009 (Go)   config namespace column (docs/research/config-hot-reload-design.md)
//   0010 (Go)   ticket CSAT columns (docs/research/game-support-systems.md P2)
//   0011 (Go)   hotpatch baseline table (docs/research/hot-patch-design.md)
//   0012 (Go)   db source registry table (docs/research/db-monitoring-design.md)
//   0013 (Go)   platform settings table (docs/architecture/config-layering.md)
//   0015 (Go)   agent_sessions.addr column (IP display in the HA
//               cross-instance node view)
//   0014 (Go)   task schedules tables (docs: cron-scheduled
//               task_schedules/run_logs)
//   0016 (Go)   function_contracts.timeout_ms column (wiring for the
//               declarative timeout execution layer)
//   0017 (Go)   admins login-security columns (failed_attempts/locked_until/
//               token_version; see todo.md T1/T2: lockout on failed logins +
//               token revocation)
//   0019 (Go)   announcements + announcement_reads (announcement system:
//               markdown announcements + popup confirmation)
//   0018 (Go)   admins.otp_enabled column (T3: per-provider MFA wiring; local
//               accounts can enable TOTP; ldap/oidc logins skip platform MFA)
//   0020 (Go)   execution_logs table (R1 execution audit trail: payload-level
//               request/response persisted)
//   0021 (Go)   function_contracts.prev_input/output_schema columns (prev
//               schema storage for one-click selector sync; when
//               sync-selectors shipped, the legacy-DB migration was missed,
//               so agent-registration upserts failed outright with SQL errors)
//   0022 (Go)   term_dictionary.display JSON column (the 57fac95df two-column→
//               JSON refactor changed only the model; legacy DBs never ran
//               AutoMigrate, so seeding kept failing with column "display"
//               does not exist)
//   0023 (Go)   component_templates.params/digest columns (U6 template
//               parameterization added Params and U11 update reminders added
//               Digest, both model-only; legacy game DBs stop running
//               AutoMigrate after baseline, so creating/updating templates
//               kept failing with column "params" does not exist)
//   0024 (Go)   soft-delete residue row cleanup (after delete paths switched
//               to hard deletes, physically purge already-soft-deleted rows
//               from page_specs/page_proposals/component_templates/
//               openapi_source_bindings/registration_warnings — they occupy
//               physical unique indexes, so recreating the same key 500s)
//   0025 (Go)   function_contracts.execution_state column (D2/T3: contract
//               execution state bound/unbound; legacy rows default to bound,
//               matching current behavior)
//   0026 (Go)   roles/admins soft-delete residue row cleanup (same family as
//               0024, covering the tables it missed: after delete paths
//               switched to hard deletes, physically purge already-soft-
//               deleted rows — the physical unique indexes on roles.name and
//               admins.username were occupied by soft-deleted rows, so
//               recreating the same name 500s)
//   0027 (Go)   menu_items table + page_specs.menu_id column (when the
//               T-M1/T-M4 menu system landed only the model changed; legacy
//               DBs stop running AutoMigrate after baseline: the menus API
//               500s on the missing table, and page save/publish chains break
//               because GORM's all-column INSERT fails with column "menu_id"
//               does not exist — same family as the 0021/0023 "model changed,
//               migration missed" incidents)
//   0028 (Go)   sdk_version_highwatermarks table (high-watermark storage for
//               the SDK sliding version gate: records the highest version
//               seen per (game_id, env, sdk_language); new tables have no
//               legacy constraint-name drift, same pattern as the 0014/0027
//               tables)
//   0031 (Go)   function_contracts.removal_pending_at column + the
//               idx_function_contracts_removal_pending sweeper-candidate
//               filter index (removal grace: transient removals defer real
//               deletion, expired ones get swept; 0021/0025 add-column
//               pattern)
//   0030 (Go)   function_version_floors table (function-level minimum SDK
//               version gate: a platform setting independent of registration
//               materialization; new-table pattern as in 0028/0029)
//   0029 (Go)   function_contract_versions table (B2 function contract change
//               history: snapshot streams of content changes per
//               (game_id, env, function_id); new tables have no legacy
//               constraint-name drift, same pattern as 0028)
//   0032 (Go)   admin_otp_recovery_codes table (MFA backup recovery codes:
//               issued once at TOTP binding, each consumed a single time; new
//               table with no legacy data, same pattern as 0028/0030)
//   0033 (Go)   admins password-policy columns (must_change_password forces a
//               password change after login + password_expires_at password
//               expiry deadline, NULL = no expiry; OPEN-ISSUES #20; same
//               add-column pattern as 0017/0018)
//   0034 (Go)   provider_metadata table (EAV persistence for provider-self-
//               reported metadata, OPEN-ISSUES #11: metadata was previously
//               in-memory only and lost on restart; new table with no legacy
//               data, same pattern as 0028/0030)
//   0035 (Go)   bug_ticket_links table (bug↔ticket many-to-many links #25:
//               new table with no legacy data, same pattern as
//               0028/0030/0032; 0034 was already taken by provider_metadata,
//               so the number shifted)
//   0036 (Go)   announcement_games table (announcement↔game many-to-many
//               binding #45: one announcement can bind multiple games,
//               unbound = visible to all servers; new table with no legacy
//               data, same pattern as 0019/0035)
//   0037 (Go)   email_verifications table (registration email verification
//               tokens, #51c second batch: stores only SHA-256 hashes, a
//               one-time used_at, and re-sending invalidates) + adds
//               email_verified to admins column-by-column (same pattern as
//               the 0033 password-policy columns)
//   0038 (Go)   cicd_integrations + cicd_builds tables (pluggable CI/CD
//               provider integration #58: external build system registration
//               + build records; game-scoped, covered in both single-DB and
//               multi-game scopes; same pattern as 0020 execution_logs)
//   0039 (Go)   games soft-delete residue row cleanup (0024/0026 family:
//               after the games delete path switched to hard deletes,
//               physically purge already-soft-deleted game rows — the
//               physical unique indexes on game_id/alias_name were occupied
//               by tombstone rows, so recreating the same name 500s;
//               confirmed in production)
//   0040 (Go)   incident_categories + incidents tables + bugs.category_id/
//               subcategory columns + seeding the default seven category rows
//               (incident-report system batch 1,
//               docs/design/incident-reports.md; tables follow the 0019/0038
//               pattern, columns the 0025 pattern, seeding is slug-idempotent
//               and inserts only missing rows)
//   0041 (Go)   incident_reports + external_tokens tables + five messages
//               columns (level/source/ref_type/ref_id/scope, with level
//               backfilled to info historically) + task_schedules.kind column
//               (backfilled to function) (incident-report system batch 4
//               §2.4/§2.5: tables follow the 0019/0038 pattern, columns the
//               0025 pattern; schedule-row seeding is not part of the
//               migration — rows land only after the Manager supports kind
//               routing)
//   0042 (Go)   alerts workflow-state quartet handle_status/handled_by/
//               handled_remark/handled_at (risk-event extension,
//               risk-control-panel-design.md §3.3; independent of the inbound
//               lifecycle status column, add-column 0033 pattern; legacy rows
//               backfilled to pending)
//   0043 (Go)   alerts scope columns game_id/env (4862 ops alert list
//               filtered by game/env; empty = platform-wide global visibility,
//               non-empty = game/env level; add-column 0033 pattern; legacy
//               rows are not backfilled — historical alerts have no scope
//               ownership, left honestly empty)
//   0044 (Go)   agent_metrics_history.probe_json column (probe statistics
//               persistence, agent-health-recovery-review.md §13.1 statistics
//               surface; add-column 0025 pattern; legacy rows are not
//               backfilled — historical windows have no statistics snapshots)
//   0045 (Go)   db_sources.owner_agent_id column (agent owning periodic DB
//               source probes, agent-health-recovery-review.md §12 R4;
//               add-column 0025 pattern; legacy rows are not backfilled —
//               historical sources have no owner = unassigned, with the server
//               diagnostic endpoint as fallback)
//   0046 (Go)   probe_events table (persistence for synthetics probe events;
//               previously it existed only on the AutoMigrate path, so
//               production postgres failed writes outright on the missing
//               table, and the MySQL-only payload `type:blob` made the
//               Migration Matrix fail directly on pg/mssql; HasTable check
//               then CreateTable, new table with no legacy constraint-name
//               drift; payload uses the driver's default bytes mapping)
//   0047 (Go)   probe_events.target_category column (external probe target
//               category 31: synthetics-agent's new targets must carry a
//               category; result rows store the execution-time snapshot for
//               filtering without proto deserialization; legacy rows are not
//               backfilled — historical uncategorized rows appear only in the
//               "all" view, ownership is not guessed)
//   0048 (Go)   page_execute_idempotencies table (D4 server-side page
//               execution idempotency: the Idempotency-Key header dedupes
//               page-bound executions — completed keys replay the result,
//               in-progress keys are rejected as result-unknown, and
//               past-window leftovers are reclaimable; new table with no
//               legacy constraint-name drift, HasTable check then CreateTable,
//               0027/0038 pattern; created inside the game-scope table set,
//               routed to physical DBs with multiGame)
//   0049 (Go)   audit_records.chain_version column (ARCH-008: pins the hash
//               algorithm and field set per row — 1=legacy DJB2 7-field
//               subset, 2=normalized SHA-256 full record; legacy rows are
//               backfilled to 1 via the column DEFAULT, existing hashes are
//               never rewritten; AddColumn pattern,
//               0015/0016/0021/0025/0027)
//   0051 (Go)   agent_metrics_history.networks/processes/ports columns +
//               agent_metrics_hourly table (OPS-010 node resource metric
//               persistence: network rx/tx rates, process list, and listening
//               port list land in the raw table, plus a 90-day hourly
//               aggregation table; add-column 0025 pattern, table 0027/0038
//               pattern; legacy rows are not backfilled — historical windows
//               lack these three surfaces, left honestly empty)
//   0052 (Go)   provision_runs table (OPS-001 cloud provisioning engine run
//               records: provider/region/size/state/output/agent id snapshot;
//               new table with no legacy constraint-name drift, HasTable check
//               then CreateTable, 0027/0038 pattern; sensitive fields
//               (bootstrap token) are not stored — only non-sensitive
//               snapshots land)
//   0053 (Go)   provision_runs.destroy_protected column (OPS-002 data-disk
//               guardrail: rejects automatic destruction when true; add-column
//               0025 pattern; missing tables are skipped (fanout replay onto
//               DBs without the feature neither errors nor creates empty
//               shells); legacy rows default to false)
//   0054 (Go)   provision_runs.destroy_approval_id column (OPS-003 dual-mode
//               approval workflow: approval record id for destruction
//               requests; add-column 0025 pattern; missing tables are
//               skipped; empty on legacy rows = no destruction approval
//               requested, matching current behavior)
//   0059 (Go)   provision_runs.cloud_init_extra column (ed541f6e audit #657:
//               ticket continuation lines lost non-sensitive cloud-init
//               custom snippets; add-column 0025 pattern; missing tables are
//               skipped; empty on legacy rows = not provided, matching
//               current behavior)
//   0060 (Go)   backups.game_id/env/source_id/source_name columns (OPS-008
//               data-plane backup/restore: game DB backup ownership registered
//               via the data source as seen by capture; add-column 0025
//               pattern + idx_backup_scope composite index; missing tables
//               are skipped; three empty columns on legacy rows =
//               platform-level backup, matching current behavior)
//   0061 (Go)   deduplicate agent_metrics_hourly and replace idx_agent_hour
//               with unique uidx_agent_hour on (agent_id, hour_start)
//   0062 (Go)   runbooks + runbook_runs tables (OPS-009 ops runbook:
//               parameterized step sequences referencing the OPS-004 deploy
//               and OPS-006 batch capabilities; new tables via CreateTable,
//               no legacy constraint-name drift)
//   0063 (Go)   agent_metrics_hourly.agent_id unified to VARCHAR(64) (review
//               finding: editing the existing 0061 migration does not rerun
//               on DBs that already executed 0061, so legacy agent_id stayed
//               unsized and forked from fresh-DB schema; a new versioned
//               migration AlterColumns the legacy table, idempotent; missing
//               tables are skipped)
//   0064 (Go)   power_requests + power_request_targets tables (OPS power
//               management: approval-gated power request headers (state
//               machine pending→executing→verifying→done/partial/failed/
//               rejected) + per-machine result rows; new tables via
//               CreateTable, indexes created together with the tables, no
//               legacy constraint-name drift; missing tables are skipped)
//   0065 (Go)   power_request_targets.status column (PWR-003 per-target
//               progress markers driving crash recovery; AddColumn + legacy
//               rows backfilled to done; missing tables are skipped)
//   0066 (Go)   external_tokens.game_allowlist/env_allowlist columns (AUD-036:
//               external incident tokens bind a game/env allow surface, with
//               issuance and queries forced to filter by token scope; JSON
//               arrays, NULL/empty = unrestricted, matching current behavior;
//               add-column 0025/0043/0053 pattern; missing tables are
//               skipped)
//   0067 (Go)   admin_refresh_tokens table (AUD-052 persistent state for
//               refresh-token rotation: redemption/replay decisions depend on
//               redeemed (used_at) and revoked records; new table via
//               CreateTable, indexes created together with the table;
//               idempotent on rerun)
//   0068 (Go)   backups.idempotency_key column + unique index (AUD-053 backup
//               creation idempotency key: a key with pending/succeeded is
//               created once, and the losing side of a concurrent double
//               write falls back to the existing row; NULL on the pointer
//               column never conflicts; missing tables are skipped)
//   0069 (Go)   business_operation_credentials table (GAME-009 approval
//               protocol D2, GAME-010 platform half: game-side execution
//               credentials for high-risk business operations — operationId
//               composite-identity unique scope + parameter fingerprint +
//               outcome state machine + D4 query/retry metering columns; new
//               table via CreateTable with no legacy drift; missing tables
//               are skipped)
//   0070 (Go)   business_operation_credentials.request_payload JSON column
//               (GAME-009 D4 automatic-retry parameter snapshot; add-column
//               0025 pattern; missing tables are skipped; NULL on legacy rows
//               = no snapshot, no automatic retry)
//   0071 (Go)   retention_cohorts.window_states/timezone/computed_at
//               (DATA-005: distinguish immature windows from computed zeros)
//   0072 (Go)   games.support_secret/support_secret_previous/
//               support_secret_version (AUD-041 player-support token registry:
//               write-only per-game HS256 secret + previous-version rotation
//               window + current kid; add-column 0025/0070/0071 pattern;
//               missing tables are skipped)

func init() {
	registerSvcMigrations()
}

// registerSvcMigrations registers this package's goose global migrations. It
// is a named function for testability: init runs only once at package load,
// while tests clear the registry with goose.ResetGlobalMigrations and call
// it again, covering the duplicate-registration panic branch (see
// migrations_register_test.go). panic is the only way Go init can express
// registration failure; fail-fast is retained.
func registerSvcMigrations() {
	if err := goose.SetGlobalMigrations(
		openapiBackfillMigration(),
		legacyCleanupMigration(),
		enumColumnsMigration(),
		supportContextMigration(),
		bugTrackerMigration(),
		toolRegistryMigration(),
		releaseMigration(),
		configNamespaceMigration(),
		ticketCSATMigration(),
		hotpatchMigration(),
		dbSourceMigration(),
		platformSettingsMigration(),
		taskSchedulesMigration(),
		agentSessionAddrMigration(),
		contractTimeoutMigration(),
		announcementTablesMigration(),
		adminLoginSecurityMigration(),
		adminMfaMigration(),
		executionLogsTableMigration(),
		contractPrevSchemaMigration(),
		termDictionaryDisplayMigration(),
		componentTemplateColumnsMigration(),
		softDeleteResidueCleanupMigration(),
		contractExecutionStateMigration(),
		roleAdminSoftDeleteCleanupMigration(),
		menuItemTablesMigration(),
		sdkVersionHighwatermarkMigration(),
		contractVersionTableMigration(),
		functionVersionFloorTableMigration(),
		contractRemovalPendingColumnMigration(),
		adminOtpRecoveryCodesMigration(),
		adminPasswordPolicyMigration(),
		providerMetadataTableMigration(),
		bugTicketLinkMigration(),
		announcementGamesTableMigration(),
		emailVerificationMigration(),
		cicdTablesMigration(),
		gameSoftDeleteResidueCleanupMigration(),
		incidentTablesMigration(),
		reportDistributionMigration(),
		alertHandlingMigration(),
		alertScopeMigration(),
		agentMetricsProbeJSONMigration(),
		dbSourceOwnerMigration(),
		probeEventsTableMigration(),
		probeEventTargetCategoryMigration(),
		pageExecuteIdempotencyTableMigration(),
		auditChainVersionMigration(),
		approvalDispatchClaimColumnsMigration(),
		agentMetricsHistoryEnrichmentMigration(),
		provisionRunsTableMigration(),
		provisionRunDestroyProtectionMigration(),
		provisionRunDestroyApprovalMigration(),
		provisionRunCloudInitExtraMigration(),
		deployTablesMigration(),
		agentLogTablesMigration(),
		batchOpTablesMigration(),
		costBudgetTablesMigration(),
		backupScopeColumnsMigration(),
		agentMetricsHourlyUniqueIndexMigration(),
		runbookTablesMigration(),
		agentMetricsHourlyAgentIDSizeMigration(),
		powerRequestTablesMigration(),
		powerRequestTargetStatusMigration(),
		externalTokenScopeColumnsMigration(),
		adminRefreshTokenTableMigration(),
		backupIdempotencyKeyMigration(),
		businessOperationCredentialsTableMigration(),
		businessOperationCredentialPayloadColumnMigration(),
		retentionCohortWindowStatesMigration(),
		gameSupportSecretColumnsMigration(),
	); err != nil {
		// panic-ok: a failure assembling the migration registry during init
		// is a development-time error (drifted migration function
		// references); the process cannot start safely (CR-FIX-22
		// exemption list).
		panic(fmt.Sprintf("svc: register goose go migrations: %v", err))
	}
}
