package cluster

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisOwnerResolver is the Redis implementation of OwnerStore: ownership leases rely on key TTL.
//
// Key layout (o: = owner):
//
//	croupier:cluster:o:owner:{agentID}  HASH{instanceID, ownerEpoch, gameID, env, lastSeenAt}  TTL=ownerTTL
//	croupier:cluster:o:agents           SET directory (discovery index for ListAliveOwners)
type RedisOwnerResolver struct {
	rdb      redis.UniversalClient
	self     *MeshInterconnect
	selfID   string
	ownerTTL time.Duration
}

// NewRedisOwnerResolver creates the Redis ownership table. ownerTTL <= 0 defaults to 3 minutes.
func NewRedisOwnerResolver(rdb redis.UniversalClient, ownerTTL time.Duration) *RedisOwnerResolver {
	if ownerTTL <= 0 {
		ownerTTL = 3 * time.Minute
	}
	return &RedisOwnerResolver{rdb: rdb, ownerTTL: ownerTTL}
}

const (
	ownerKeyPrefix = "croupier:cluster:o:owner:"
	ownerDirKey    = "croupier:cluster:o:agents"
)

func ownerKey(agentID string) string { return ownerKeyPrefix + agentID }

// touchScript renews atomically: only extends TTL if the record still belongs to this instance (no-op if taken over).
var touchScript = redis.NewScript(`
local v = redis.call('HGET', KEYS[1], 'instanceID')
if v == ARGV[1] then
  return redis.call('EXPIRE', KEYS[1], ARGV[2])
end
return 0
`)

// releaseScript releases atomically: deletes the record and directory entry only if the
// record still belongs to this instance (a read-then-delete two-step version would
// wrongly delete new ownership if another instance Claims between the check and delete).
var releaseScript = redis.NewScript(`
local v = redis.call('HGET', KEYS[1], 'instanceID')
if v == ARGV[1] then
  redis.call('DEL', KEYS[1])
  redis.call('SREM', KEYS[2], ARGV[2])
  return 1
end
return 0
`)

// ClaimOwner claims ownership (overwrite: takes over when an Agent reconnects to a new instance).
func (r *RedisOwnerResolver) ClaimOwner(ctx context.Context, agentID, gameID, env, instanceID string, epoch uint64, labels map[string]string) error {
	if r == nil || r.rdb == nil {
		return fmt.Errorf("redis owner store not configured")
	}
	fields := map[string]interface{}{
		"instanceID": instanceID,
		"ownerEpoch": strconv.FormatUint(epoch, 10),
		"gameID":     gameID,
		"env":        env,
		"labels":     encodeOwnerLabels(labels),
		"lastSeenAt": strconv.FormatInt(time.Now().UTC().Unix(), 10),
	}
	pipe := r.rdb.Pipeline()
	pipe.HSet(ctx, ownerKey(agentID), fields)
	pipe.Expire(ctx, ownerKey(agentID), r.ownerTTL)
	pipe.SAdd(ctx, ownerDirKey, agentID)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("cluster: claim owner: %w", err)
	}
	return nil
}

// Touch renews the lease (Agent heartbeat path; silently no-op if the record was taken over).
func (r *RedisOwnerResolver) Touch(ctx context.Context, agentID string) error {
	return touchScript.Run(ctx, r.rdb,
		[]string{ownerKey(agentID)},
		r.selfInstanceID(), strconv.FormatInt(int64(r.ownerTTL.Seconds()), 10),
	).Err()
}

// Release releases ownership (only records held by this instance; the atomic script prevents deleting new ownership).
func (r *RedisOwnerResolver) Release(ctx context.Context, agentID string) error {
	if err := releaseScript.Run(ctx, r.rdb,
		[]string{ownerKey(agentID), ownerDirKey},
		r.selfInstanceID(), agentID,
	).Err(); err != nil {
		return fmt.Errorf("cluster: release owner: %w", err)
	}
	return nil
}

func (r *RedisOwnerResolver) readOwner(ctx context.Context, agentID string) (*AgentOwnerRecord, bool, error) {
	fields, err := r.rdb.HGetAll(ctx, ownerKey(agentID)).Result()
	if err != nil {
		return nil, false, fmt.Errorf("cluster: read owner %s: %w", agentID, err)
	}
	if len(fields) == 0 {
		return nil, false, nil
	}
	epoch, _ := strconv.ParseUint(fields["ownerEpoch"], 10, 64)
	lastSeenUnix, _ := strconv.ParseInt(fields["lastSeenAt"], 10, 64)
	return &AgentOwnerRecord{
		AgentID:    agentID,
		InstanceID: fields["instanceID"],
		OwnerEpoch: epoch,
		GameID:     fields["gameID"],
		Env:        fields["env"],
		LabelsMap:  decodeOwnerLabels(fields["labels"]),
		LastSeenAt: time.Unix(lastSeenUnix, 0).UTC(),
	}, true, nil
}

// ResolveOwner returns the live instance holding the Agent (peers cross-validation,
// semantics aligned with DBOwnerResolver: owner record within TTL and the instance's membership lease is alive).
func (r *RedisOwnerResolver) ResolveOwner(ctx context.Context, agentID string) (*PeerInfo, error) {
	rec, found, err := r.readOwner(ctx, agentID)
	if err != nil || !found {
		return nil, err
	}
	selfID := r.selfInstanceID()
	if rec.InstanceID == selfID {
		return &PeerInfo{InstanceID: rec.InstanceID, Epoch: rec.OwnerEpoch}, nil
	}
	if r.self != nil {
		for _, p := range r.self.Peers() {
			if p.InstanceID == rec.InstanceID && p.Epoch >= rec.OwnerEpoch {
				return &p, nil
			}
		}
		return nil, nil
	}
	return &PeerInfo{InstanceID: rec.InstanceID, Epoch: rec.OwnerEpoch}, nil
}

// FindOwner reads back the ownership record (an expired key is treated as absent).
func (r *RedisOwnerResolver) FindOwner(ctx context.Context, agentID string) (*AgentOwnerRecord, error) {
	rec, found, err := r.readOwner(ctx, agentID)
	if err != nil || !found {
		return nil, err
	}
	return rec, nil
}

// ListAliveOwners returns all ownership records within TTL (TTL is guaranteed by key
// lifetime; leftover IDs in the directory are lazily cleaned up).
func (r *RedisOwnerResolver) ListAliveOwners(ctx context.Context) ([]AgentOwnerRecord, error) {
	ids, err := r.rdb.SMembers(ctx, ownerDirKey).Result()
	if err != nil {
		return nil, fmt.Errorf("cluster: list owner dir: %w", err)
	}
	records := make([]AgentOwnerRecord, 0, len(ids))
	var stale []string
	for _, id := range ids {
		rec, found, err := r.readOwner(ctx, id)
		if err != nil {
			return nil, err
		}
		if !found {
			stale = append(stale, id)
			continue
		}
		records = append(records, *rec)
	}
	if len(stale) > 0 {
		_ = r.rdb.SRem(ctx, ownerDirKey, stale).Err()
	}
	sort.Slice(records, func(i, j int) bool { return records[i].AgentID < records[j].AgentID })
	return records, nil
}

// CountAgentsByOwner aggregates the number of active agents held per instance.
func (r *RedisOwnerResolver) CountAgentsByOwner(ctx context.Context) (map[string]int64, error) {
	records, err := r.ListAliveOwners(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(records))
	for _, rec := range records {
		out[rec.InstanceID]++
	}
	return out, nil
}

// SelfOwnerScope returns the agent's scope only when this instance is the current Claim holder.
func (r *RedisOwnerResolver) SelfOwnerScope(ctx context.Context, agentID string) (gameID, env string, ok bool) {
	rec, found, err := r.readOwner(ctx, agentID)
	if err != nil || !found || rec.InstanceID != r.selfInstanceID() {
		return "", "", false
	}
	return rec.GameID, rec.Env, true
}

// SetMesh injects the mesh (cross-validates instance leases when resolving owners).
func (r *RedisOwnerResolver) SetMesh(m *MeshInterconnect) { r.self = m }

// SetSelfID explicitly sets this instance's ID (for no-mesh scenarios; the production main path uses SetMesh).
func (r *RedisOwnerResolver) SetSelfID(id string) { r.selfID = id }

func (r *RedisOwnerResolver) selfInstanceID() string {
	if r.selfID != "" {
		return r.selfID
	}
	if r.self != nil {
		return r.self.SelfInfo().InstanceID
	}
	return ""
}

var _ OwnerStore = (*RedisOwnerResolver)(nil)
