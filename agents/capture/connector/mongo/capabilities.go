package mongo

import "github.com/cuihairu/croupier/agents/capture/connector"

// MongoCapabilities capability declaration (honest boundaries, consumed by server publish validation):
//   - afterImage: insert/replace always carries the full after image; update goes through updateLookup
//     (if the row was already deleted there is no image to emit → the connector skips it, no fabrication).
//   - beforeImage: conservatively false in v1 — updateLookup gives the after image, not the before image;
//     before images require changeStreamPreAndPostImages (separate collection, not required in v1). With
//     false declared, the capability-aware guard in gate lint rejects rules that depend on before images, taking effect honestly.
//   - transactionMetadata: off. Events may carry txnNumber/lsid, but the Connector cannot
//     mark the final event of a transaction; recovery requires full transaction boundaries, so partial metadata must not be reported as full capability.
//   - snapshot: not supported (Snapshot explicitly returns ErrUnsupportedSnapshot).
//   - resumableCheckpoint: resume token is stably persistable (LSN equivalent).
//   - pushdown: the pipeline $match is a stream-level whitelist transform, not a subscription-level filter.
func MongoCapabilities() connector.Capabilities {
	return connector.Capabilities{
		AfterImage:          true,
		TransactionMetadata: false,
		ResumableCheckpoint: true,
	}
}
