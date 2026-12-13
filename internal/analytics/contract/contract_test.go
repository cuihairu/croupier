package contract

import (
	"slices"
	"testing"
	"time"
)

func TestEventAllowlistAndAliases(t *testing.T) {
	for _, raw := range []string{"login", " User.Login ", "session.start", "heartbeat", "level_up", "MAIL_CLAIM"} {
		if !IsPlayerEvent(raw) {
			t.Fatalf("expected %q to be a player event", raw)
		}
	}
	for _, raw := range []string{"server_heartbeat", "config_sync", "worker_flush", "", "unknown_event"} {
		if IsPlayerEvent(raw) {
			t.Fatalf("system/unknown event %q must not count as player activity", raw)
		}
	}
	if NormalizeEvent("user.register") != "register" || NormalizeEvent("session.start") != "session_start" {
		t.Fatal("OTel alias normalization drifted")
	}
	if !IsOnlineEvent("session.start") || !IsOnlineEvent("heartbeat") || IsOnlineEvent("login") {
		t.Fatal("online event set drifted")
	}
	dauVariants := PlayerEventVariants()
	if !slices.Contains(dauVariants, "user.login") || !slices.Contains(dauVariants, "login") {
		t.Fatalf("player variants missing alias: %v", dauVariants)
	}
	if slices.Contains(dauVariants, "server_heartbeat") {
		t.Fatal("system event leaked into rebuild variants")
	}
	onlineVariants := OnlineEventVariants()
	if !slices.Contains(onlineVariants, "session.start") || slices.Contains(onlineVariants, "user.login") {
		t.Fatalf("online variants drifted: %v", onlineVariants)
	}
}

func TestPaymentStatusClosedSet(t *testing.T) {
	for raw, want := range map[string]string{
		"paid": "paid", "SUCCESS": "paid", "success": "paid",
		"Refunded": "refunded", "failed": "failed",
	} {
		got, ok := NormalizePaymentStatus(raw)
		if !ok || got != want {
			t.Fatalf("NormalizePaymentStatus(%q) = %q/%v, want %q/true", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "pending", "chargeback", "cancelled"} {
		if _, ok := NormalizePaymentStatus(raw); ok {
			t.Fatalf("status %q outside v1 closed set must be rejected", raw)
		}
	}
}

func TestBusinessDayBoundsUTC(t *testing.T) {
	sh, err := ResolveLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	// A3: 2026-06-15 16:30 UTC == 2026-06-16 00:30 Asia/Shanghai (+8).
	ts := time.Date(2026, 6, 15, 16, 30, 0, 0, time.UTC)
	if got := BusinessDay(ts, sh); got != "2026-06-16" {
		t.Fatalf("BusinessDay = %s, want 2026-06-16", got)
	}
	if got := BusinessDay(ts, nil); got != "2026-06-15" {
		t.Fatalf("default UTC BusinessDay = %s, want 2026-06-15", got)
	}
	start, end, err := DayBoundsUTC("2026-06-16", sh)
	if err != nil {
		t.Fatal(err)
	}
	if !start.Equal(time.Date(2026, 6, 15, 16, 0, 0, 0, time.UTC)) ||
		!end.Equal(time.Date(2026, 6, 16, 16, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected UTC bounds: %v .. %v", start, end)
	}
	if loc, err := ResolveLocation(""); err != nil || loc != time.UTC {
		t.Fatalf("empty tz must resolve to UTC, got %v/%v", loc, err)
	}
	if _, err := ResolveLocation("Not/AZone"); err == nil {
		t.Fatal("invalid timezone must error")
	}
}
