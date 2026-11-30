package session

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/cuihairu/croupier/agents/devops/config"
)

// Allowlist is the whitelist (§7.6: operators may act, but only against allowlisted
// hosts/ports; anything outside the allowlist is rejected). Exact-match semantics:
// host is a case-insensitive exact match, ports/protocols must be listed explicitly —
// no CIDR, no wildcards, no implicit default allow.
//
// Hot-reload semantics: the snapshot is replaced atomically as a whole (Swap; configsync
// apply dispatch lands here) — Check always reads one fully consistent list, never torn;
// invalid lists are already validated and rejected on the apply side (keep last-good),
// so this type performs no second validation.
type Allowlist struct {
	snap atomic.Pointer[allowSnapshot]
}

// allowSnapshot is an immutable snapshot of the list (read-only once constructed).
type allowSnapshot struct {
	entries []config.AllowHost
	byHost  map[string][]config.AllowHost
}

// NewAllowlist builds the allowlist (entries must already be validated by config.Validate:
// host/ports/protocols non-empty, ports valid).
func NewAllowlist(entries []config.AllowHost) *Allowlist {
	a := &Allowlist{}
	a.snap.Store(buildSnapshot(entries))
	return a
}

func buildSnapshot(entries []config.AllowHost) *allowSnapshot {
	s := &allowSnapshot{entries: entries, byHost: make(map[string][]config.AllowHost, len(entries))}
	for _, e := range entries {
		key := strings.ToLower(strings.TrimSpace(e.Host))
		s.byHost[key] = append(s.byHost[key], e)
	}
	return s
}

// Swap atomically replaces the whole list (hot-effective on configsync dispatch; the
// list sizes before/after are returned for logging).
func (a *Allowlist) Swap(entries []config.AllowHost) (prev, cur int) {
	old := a.snap.Load()
	a.snap.Store(buildSnapshot(entries))
	return len(old.entries), len(entries)
}

// Len returns the number of entries in the current list.
func (a *Allowlist) Len() int {
	return len(a.snap.Load().entries)
}

// Check verifies whether (host, port, protocol) is inside the allowlist; anything else
// is rejected (the error message names the reason and can feed the audit summary).
func (a *Allowlist) Check(host string, port int, p Protocol) error {
	snap := a.snap.Load()
	key := strings.ToLower(strings.TrimSpace(host))
	entries, ok := snap.byHost[key]
	if !ok {
		return fmt.Errorf("host %q not in allowlist", host)
	}
	for _, e := range entries {
		portOK := false
		for _, allowed := range e.Ports {
			if allowed == port {
				portOK = true
				break
			}
		}
		if !portOK {
			continue
		}
		for _, proto := range e.Protocols {
			if Protocol(strings.ToLower(strings.TrimSpace(proto))) == p {
				return nil
			}
		}
	}
	// Host is listed but port/protocol does not match: distinguish port vs protocol for a readable error.
	for _, e := range entries {
		for _, allowed := range e.Ports {
			if allowed == port {
				return fmt.Errorf("protocol %s not allowed for %s:%d", p, host, port)
			}
		}
	}
	return fmt.Errorf("port %d not allowed for %s", port, host)
}
