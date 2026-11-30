package pg

import "github.com/cuihairu/croupier/agents/capture/connector"

// PostgresCapabilities is this source's capability self-report (the PG
// logical replication implementation face of connector profile §3.1; the data
// source behind the registered captureConnectorCapabilities labels, consumed
// by the capability-aware lint in the server publish check). Honest
// accounting (the same rules as the MySQL side):
//   - afterImage: the after image of a change is always available (pgoutput
//     always sends the new tuple);
//   - transactionMetadata: xid + transaction boundaries + LSN positions
//     (Begin/Commit messages);
//   - resumableCheckpoint: replication slot confirmed_flush_lsn resume;
//   - beforeImage: depends on the source's REPLICA IDENTITY ('d'/'i' yield
//     only identity-key columns, 'f' yields the full row, 'n' yields no old
//     image) — the agent can neither reliably detect it nor force the source
//     configuration, so it is declared conservatively as false (same
//     accounting as MySQL binlog_row_image); runtime events express old-image
//     availability truthfully ('K' tuple = identity keys only, missing = nil);
//   - snapshot: a real consistent snapshot is implemented. Snapshot uses the
//     consistent point returned by EXPORT_SNAPSHOT on a temporary logical
//     slot, then scans table by table inside an independent read-only
//     REPEATABLE READ transaction after SET TRANSACTION SNAPSHOT;
//   - schemaHistory: continuous DDL/schema evolution history is implemented —
//     the decoder records structural changes (column name/type OID/typmod)
//     keyed by the Relation-message position as versioned column-type mappings
//     (SchemaVersion revision + schema.History); on recovery, an old event's
//     column set can be validated against its transaction position (columns
//     outside the referenced point → rejected); see pkg/cdc/schema and
//     Decoder.SchemaHistory. PITR is still not claimed (point-in-time recovery
//     beyond the full transaction-boundary capability is not implemented);
//   - pushdown: none (table filtering is agent-side code filtering, not
//     pushed down to the source).
func PostgresCapabilities() connector.Capabilities {
	return connector.Capabilities{
		AfterImage:          true,
		TransactionMetadata: true,
		Snapshot:            true,
		ResumableCheckpoint: true,
		SchemaHistory:       true,
	}
}
