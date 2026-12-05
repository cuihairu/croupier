package store

import (
	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/events"
)

// Analytics emit wiring (DGR-008): business nodes forward events to the
// demo-game Emitter in the background. The emitter is optional (nil =
// analytics disabled, every demo test runs without one) and its EmitAsync
// never blocks or fails the caller — an unreachable ingest endpoint leaves
// the business chain untouched.

// SetEmitter attaches the analytics emitter (nil detaches). Call once during
// process startup, before the SDK client registers handlers.
func (s *Store) SetEmitter(em *events.Emitter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emitter = em
}

// emitAsync forwards one business event; a no-op without an attached
// emitter. The payload must be event-local values (never pointers into the
// store state — EmitAsync serializes it on its own goroutine).
func (s *Store) emitAsync(eventType string, payload map[string]any) {
	s.mu.RLock()
	em := s.emitter
	s.mu.RUnlock()
	if em == nil {
		return
	}
	em.EmitAsync(eventType, payload)
}
