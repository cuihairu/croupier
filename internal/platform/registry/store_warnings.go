package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"time"
)

// DeleteRegistrationWarning deletes a single registration warning (key is the dedup primary key).
func (s *Store) DeleteRegistrationWarning(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.registrationWarnings[key]; !ok {
		return false
	}
	delete(s.registrationWarnings, key)
	return true
}

// DeleteAllRegistrationWarnings clears all registration warnings ("Clear All" UI).
// Returns the number of entries removed.
func (s *Store) DeleteAllRegistrationWarnings() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.registrationWarnings)
	s.registrationWarnings = map[string]*FunctionRegistrationWarning{}
	return n
}

// MarkRegistrationWarningRead marks a single warning as read.
func (s *Store) MarkRegistrationWarningRead(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.registrationWarnings[key]
	if !ok || item == nil {
		return false
	}
	item.Read = true
	return true
}

// MarkAllRegistrationWarningsRead marks all warnings as read and returns the count.
func (s *Store) MarkAllRegistrationWarningsRead() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, item := range s.registrationWarnings {
		if item != nil && !item.Read {
			item.Read = true
			n++
		}
	}
	return n
}

// Design-debt cleanup: the old signature declared error, but the in-memory
// implementation always returned nil; the error return value was removed.
func (s *Store) UpsertRegistrationWarning(ctx context.Context, item FunctionRegistrationWarning) {
	if item.Message == "" {
		return
	}
	key := item.Key
	if key == "" {
		// Use SHA-256 hash for fixed-length key, include game_id and env for isolation
		h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%s", item.GameID, item.Env, item.AgentID, item.FunctionID, item.Code, item.Message)))
		key = hex.EncodeToString(h[:16]) // Use first 16 bytes (32 hex chars) for brevity
	}
	now := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.registrationWarnings == nil {
		s.registrationWarnings = make(map[string]*FunctionRegistrationWarning)
	}
	existing, ok := s.registrationWarnings[key]
	if !ok || existing == nil {
		cp := item
		cp.Key = key
		if cp.FirstSeen.IsZero() {
			cp.FirstSeen = now
		}
		if cp.LastSeen.IsZero() {
			cp.LastSeen = cp.FirstSeen
		}
		if cp.Count <= 0 {
			cp.Count = 1
		}
		s.registrationWarnings[key] = &cp
		return
	}
	existing.Count++
	existing.LastSeen = now
	if existing.Version == "" && item.Version != "" {
		existing.Version = item.Version
	}
	if existing.AgentID == "" && item.AgentID != "" {
		existing.AgentID = item.AgentID
	}
	if existing.FunctionID == "" && item.FunctionID != "" {
		existing.FunctionID = item.FunctionID
	}
}

func (s *Store) ListRegistrationWarnings(filter RegistrationWarningFilter) []FunctionRegistrationWarning {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]FunctionRegistrationWarning, 0, len(s.registrationWarnings))
	for _, item := range s.registrationWarnings {
		if item == nil {
			continue
		}
		if filter.GameID != "" && item.GameID != filter.GameID {
			continue
		}
		if filter.Env != "" && item.Env != filter.Env {
			continue
		}
		if filter.AgentID != "" && item.AgentID != filter.AgentID {
			continue
		}
		if filter.FunctionID != "" && item.FunctionID != filter.FunctionID {
			continue
		}
		if filter.Code != "" && item.Code != filter.Code {
			continue
		}
		out = append(out, *item)
	}
	// Sort by most recent warnings first.
	sort.Slice(out, func(i, j int) bool {
		return out[i].LastSeen.After(out[j].LastSeen)
	})
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out
}

// RemoveRegistrationWarnings deletes matching registration warnings (fix
// loop: when a provider scope is corrected and a subsequent registration
// agrees, historical mismatch warnings are cleared — business-layer warning
// lifecycle follows registration behavior, not the ops alert state machine).
func (s *Store) RemoveRegistrationWarnings(filter RegistrationWarningFilter) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	for key, item := range s.registrationWarnings {
		if item == nil {
			continue
		}
		if filter.GameID != "" && item.GameID != filter.GameID {
			continue
		}
		if filter.Env != "" && item.Env != filter.Env {
			continue
		}
		if filter.AgentID != "" && item.AgentID != filter.AgentID {
			continue
		}
		if filter.FunctionID != "" && item.FunctionID != filter.FunctionID {
			continue
		}
		if filter.Code != "" && item.Code != filter.Code {
			continue
		}
		delete(s.registrationWarnings, key)
		removed++
	}
	return removed
}
