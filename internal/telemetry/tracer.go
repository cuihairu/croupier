package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// GameTracer tracks game events
type GameTracer struct {
	tracer  trace.Tracer
	metrics *GameMetrics
	bridge  *AnalyticsBridge
}

// NewGameTracer creates a game tracer
func NewGameTracer(tracer trace.Tracer, metrics *GameMetrics, bridge *AnalyticsBridge) *GameTracer {
	return &GameTracer{
		tracer:  tracer,
		metrics: metrics,
		bridge:  bridge,
	}
}

// === Session management ===

// SessionStartRequest is a session start request
type SessionStartRequest struct {
	UserID     string
	SessionID  string
	Platform   string
	Region     string
	GameType   string
	GenreCode  string
	AppVersion string
	EntryPoint string
	CampaignID string
	DeviceID   string
}

// StartUserSession starts a user session (top-level trace)
func (t *GameTracer) StartUserSession(ctx context.Context, req SessionStartRequest) (context.Context, trace.Span) {
	// Create a new trace (one trace per game session)
	ctx, span := t.tracer.Start(ctx, EventSessionStart,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			GameUserIDKey.String(req.UserID),
			GameSessionIDKey.String(req.SessionID),
			GamePlatformKey.String(req.Platform),
			GameRegionKey.String(req.Region),
			GameTypeKey.String(req.GameType),
			GameGenreKey.String(req.GenreCode),
			GameVersionKey.String(req.AppVersion),
			SessionEntryPointKey.String(req.EntryPoint),
		),
	)

	// Record session start metrics
	t.metrics.SessionCounter.Add(ctx, 1, metric.WithAttributes(
		GamePlatformKey.String(req.Platform),
		GameRegionKey.String(req.Region),
		GameTypeKey.String(req.GameType),
	))

	// Record user login metrics
	t.metrics.UserLoginCounter.Add(ctx, 1, metric.WithAttributes(
		GamePlatformKey.String(req.Platform),
		GameRegionKey.String(req.Region),
	))

	// Send an Analytics event
	if t.bridge != nil {
		t.bridge.SendSessionEvent(ctx, EventSessionStart, span, req.UserID, req.SessionID, req.Platform, req.Region, map[string]interface{}{
			"game_type":   req.GameType,
			"genre_code":  req.GenreCode,
			"app_version": req.AppVersion,
			"entry_point": req.EntryPoint,
			"campaign_id": req.CampaignID,
			"device_id":   req.DeviceID,
		})
	}

	return ctx, span
}

// SessionEndRequest is a session end request
type SessionEndRequest struct {
	UserID     string
	SessionID  string
	DurationMs int64
	CauseOfEnd string // normal/crash/disconnect/quit
}

// EndUserSession ends a user session
func (t *GameTracer) EndUserSession(ctx context.Context, req SessionEndRequest) {
	span := trace.SpanFromContext(ctx)
	if span != nil {
		span.SetName(EventSessionEnd)
		span.SetAttributes(
			SessionDurationKey.Int64(req.DurationMs),
			SessionCauseEndKey.String(req.CauseOfEnd),
		)

		// Record the session duration distribution
		t.metrics.SessionDuration.Record(ctx, float64(req.DurationMs), metric.WithAttributes(
			SessionCauseEndKey.String(req.CauseOfEnd),
		))

		// Send an Analytics event
		if t.bridge != nil {
			t.bridge.SendSessionEvent(ctx, EventSessionEnd, span, req.UserID, req.SessionID, "", "", map[string]interface{}{
				"duration_ms": req.DurationMs,
				"cause_end":   req.CauseOfEnd,
			})
		}

		if req.CauseOfEnd == "normal" {
			span.SetStatus(codes.Ok, "Session ended normally")
		} else {
			span.SetStatus(codes.Error, fmt.Sprintf("Session ended: %s", req.CauseOfEnd))
		}

		span.End()
	}
}

// === Level playthrough trace ===

// LevelStartRequest is a level start request
type LevelStartRequest struct {
	UserID       string
	SessionID    string
	LevelID      string
	ChapterID    string
	StageID      string
	Difficulty   string
	WaveIndex    int
	AttemptIndex int
	IsBossWave   bool
}

// StartLevelPlaythrough starts a level playthrough trace
func (t *GameTracer) StartLevelPlaythrough(ctx context.Context, req LevelStartRequest) (context.Context, trace.Span) {
	ctx, span := t.tracer.Start(ctx, EventProgressionStart,
		trace.WithAttributes(
			GameUserIDKey.String(req.UserID),
			GameSessionIDKey.String(req.SessionID),
			ProgressionLevelIDKey.String(req.LevelID),
			ProgressionChapterIDKey.String(req.ChapterID),
			ProgressionDifficultyKey.String(req.Difficulty),
			ProgressionWaveKey.Int(req.WaveIndex),
			attribute.Int("progression.attempt_index", req.AttemptIndex),
			attribute.Bool("progression.is_boss_wave", req.IsBossWave),
		),
	)

	t.metrics.LevelStartCounter.Add(ctx, 1, metric.WithAttributes(
		ProgressionLevelIDKey.String(req.LevelID),
		ProgressionDifficultyKey.String(req.Difficulty),
	))

	return ctx, span
}

// LevelCompleteRequest is a level complete request
type LevelCompleteRequest struct {
	LevelID         string
	DurationMs      int64
	Stars           int
	Retries         int
	WaveIndex       int
	HeartsRemaining int
	Difficulty      string
}

// CompleteLevelPlaythrough completes a level playthrough
func (t *GameTracer) CompleteLevelPlaythrough(ctx context.Context, result LevelCompleteRequest) {
	span := trace.SpanFromContext(ctx)
	if span != nil {
		span.SetName(EventProgressionComplete)
		span.SetAttributes(
			ProgressionStarsKey.Int(result.Stars),
			ProgressionRetriesKey.Int(result.Retries),
			attribute.Int64("progression.duration_ms", result.DurationMs),
			ProgressionWaveKey.Int(result.WaveIndex),
			attribute.Int("progression.hearts_remaining", result.HeartsRemaining),
			attribute.Bool("progression.success", true),
		)

		// Record level completion metrics
		t.metrics.LevelCompleteCounter.Add(ctx, 1, metric.WithAttributes(
			ProgressionLevelIDKey.String(result.LevelID),
			ProgressionDifficultyKey.String(result.Difficulty),
		))

		// Record the retry count distribution
		t.metrics.LevelRetries.Record(ctx, float64(result.Retries), metric.WithAttributes(
			ProgressionLevelIDKey.String(result.LevelID),
		))

		// Send an Analytics event
		if t.bridge != nil {
			t.bridge.SendProgressionEvent(ctx, EventProgressionComplete, span, "", "", result.LevelID, map[string]interface{}{
				"duration_ms":      result.DurationMs,
				"stars":            result.Stars,
				"retries":          result.Retries,
				"wave_index":       result.WaveIndex,
				"hearts_remaining": result.HeartsRemaining,
				"difficulty":       result.Difficulty,
			})
		}

		span.SetStatus(codes.Ok, "Level completed successfully")
		span.End()
	}
}

// LevelFailRequest is a level fail request
type LevelFailRequest struct {
	LevelID         string
	DurationMs      int64
	Reason          string
	FailWave        int
	HeartsRemaining int
	Difficulty      string
}

// FailLevelPlaythrough marks a level playthrough as failed
func (t *GameTracer) FailLevelPlaythrough(ctx context.Context, result LevelFailRequest) {
	span := trace.SpanFromContext(ctx)
	if span != nil {
		span.SetName(EventProgressionFail)
		span.SetAttributes(
			attribute.String("progression.fail_reason", result.Reason),
			ProgressionWaveKey.Int(result.FailWave),
			attribute.Int64("progression.duration_ms", result.DurationMs),
			attribute.Int("progression.hearts_remaining", result.HeartsRemaining),
			attribute.Bool("progression.success", false),
		)

		t.metrics.LevelFailCounter.Add(ctx, 1, metric.WithAttributes(
			ProgressionLevelIDKey.String(result.LevelID),
			attribute.String("fail_reason", result.Reason),
			ProgressionDifficultyKey.String(result.Difficulty),
		))

		span.SetStatus(codes.Error, fmt.Sprintf("Level failed: %s", result.Reason))
		span.End()
	}
}

// === Match system trace ===

// MatchStartRequest is a match start request
type MatchStartRequest struct {
	UserID        string
	SessionID     string
	MatchID       string
	GameMode      string
	QueueType     string
	MapID         string
	QueueTimeMs   int
	MMR           int
	TeamID        string
	DeckID        string
	DeckArchetype string
}

// StartMatch starts a match
func (t *GameTracer) StartMatch(ctx context.Context, req MatchStartRequest) (context.Context, trace.Span) {
	ctx, span := t.tracer.Start(ctx, EventMatchStart,
		trace.WithAttributes(
			GameUserIDKey.String(req.UserID),
			GameSessionIDKey.String(req.SessionID),
			MatchIDKey.String(req.MatchID),
			MatchModeKey.String(req.GameMode),
			MatchQueueTypeKey.String(req.QueueType),
			MatchMapIDKey.String(req.MapID),
			attribute.Int("match.queue_time_ms", req.QueueTimeMs),
			attribute.Int("match.mmr", req.MMR),
			CardDeckIDKey.String(req.DeckID),
			CardArchetypeKey.String(req.DeckArchetype),
		),
	)

	// Record matchmaking wait time
	t.metrics.QueueTime.Record(ctx, float64(req.QueueTimeMs), metric.WithAttributes(
		MatchQueueTypeKey.String(req.QueueType),
		MatchModeKey.String(req.GameMode),
	))

	t.metrics.MatchStartCounter.Add(ctx, 1, metric.WithAttributes(
		MatchModeKey.String(req.GameMode),
	))

	return ctx, span
}

// MatchEndRequest is a match end request
type MatchEndRequest struct {
	MatchID       string
	MatchResult   string // win/lose/draw/abandon
	DurationMs    int64
	GameMode      string
	Kills         int
	Deaths        int
	Assists       int
	DamageDone    int
	DamageTaken   int
	Surrender     bool
	DeckID        string
	DeckArchetype string
}

// EndMatch ends a match
func (t *GameTracer) EndMatch(ctx context.Context, result MatchEndRequest) {
	span := trace.SpanFromContext(ctx)
	if span != nil {
		span.SetName(EventMatchEnd)
		span.SetAttributes(
			MatchResultKey.String(result.MatchResult),
			MatchDurationKey.Int64(result.DurationMs),
			attribute.Int("match.kills", result.Kills),
			attribute.Int("match.deaths", result.Deaths),
			attribute.Int("match.assists", result.Assists),
			attribute.Int("match.damage_done", result.DamageDone),
			attribute.Int("match.damage_taken", result.DamageTaken),
			attribute.Bool("match.surrender", result.Surrender),
			CardDeckIDKey.String(result.DeckID),
			CardArchetypeKey.String(result.DeckArchetype),
		)

		// Record match duration
		t.metrics.MatchDuration.Record(ctx, float64(result.DurationMs), metric.WithAttributes(
			MatchModeKey.String(result.GameMode),
			MatchResultKey.String(result.MatchResult),
		))

		t.metrics.MatchEndCounter.Add(ctx, 1, metric.WithAttributes(
			MatchResultKey.String(result.MatchResult),
			MatchModeKey.String(result.GameMode),
		))

		if result.MatchResult == "win" {
			span.SetStatus(codes.Ok, "Match won")
		} else {
			span.SetStatus(codes.Ok, fmt.Sprintf("Match result: %s", result.MatchResult))
		}

		span.End()
	}
}

// === Economy system ===

// EconomyTransaction is an economy transaction
type EconomyTransaction struct {
	UserID       string
	Currency     string
	CurrencyKind string // soft/hard/real
	Amount       float64
	Type         string // earn/spend
	Source       string // for earn: kill_enemy/wave_bonus/quest/ad_reward/offline
	Sink         string // for spend: tower_build/tower_upgrade/ability/unlock/boost
	ItemID       string
	BalanceAfter float64
}

// TrackEconomyTransaction tracks an economy transaction
func (t *GameTracer) TrackEconomyTransaction(ctx context.Context, transaction EconomyTransaction) {
	var eventName string
	var attributes []attribute.KeyValue

	baseAttrs := []attribute.KeyValue{
		GameUserIDKey.String(transaction.UserID),
		EconomyCurrencyKey.String(transaction.Currency),
		EconomyCurrencyKindKey.String(transaction.CurrencyKind),
		EconomyAmountKey.Float64(transaction.Amount),
		attribute.String("economy.item_id", transaction.ItemID),
		attribute.Float64("economy.balance_after", transaction.BalanceAfter),
	}

	if transaction.Type == "earn" {
		eventName = EventEconomyEarn
		attributes = append(baseAttrs, EconomySourceKey.String(transaction.Source))

		t.metrics.CurrencyEarn.Add(ctx, transaction.Amount, metric.WithAttributes(
			EconomyCurrencyKey.String(transaction.Currency),
			EconomySourceKey.String(transaction.Source),
			EconomyCurrencyKindKey.String(transaction.CurrencyKind),
		))
	} else {
		eventName = EventEconomySpend
		attributes = append(baseAttrs, EconomySinkKey.String(transaction.Sink))

		t.metrics.CurrencySpend.Add(ctx, transaction.Amount, metric.WithAttributes(
			EconomyCurrencyKey.String(transaction.Currency),
			EconomySinkKey.String(transaction.Sink),
			EconomyCurrencyKindKey.String(transaction.CurrencyKind),
		))
	}

	ctx, span := t.tracer.Start(ctx, eventName, trace.WithAttributes(attributes...))
	span.End()

	// Send an Analytics event
	if t.bridge != nil {
		t.bridge.SendEconomyEvent(ctx, eventName, span, transaction.UserID, transaction.Currency, transaction.Amount, map[string]interface{}{
			"currency_kind": transaction.CurrencyKind,
			"item_id":       transaction.ItemID,
			"balance_after": transaction.BalanceAfter,
			"source":        transaction.Source,
			"sink":          transaction.Sink,
		})
	}
}

// === Monetization system ===

// PurchaseFlow is a purchase flow
type PurchaseFlow struct {
	UserID          string
	OrderID         string
	SKUID           string
	PriceUSD        float64
	CurrencyCode    string
	PaymentProvider string
}

// StartPurchase starts a purchase flow
func (t *GameTracer) StartPurchase(ctx context.Context, purchase PurchaseFlow) (context.Context, trace.Span) {
	ctx, span := t.tracer.Start(ctx, EventMonetizationPurchaseAttempt,
		trace.WithAttributes(
			GameUserIDKey.String(purchase.UserID),
			MonetizationOrderIDKey.String(purchase.OrderID),
			MonetizationSKUKey.String(purchase.SKUID),
			MonetizationPriceKey.Float64(purchase.PriceUSD),
			attribute.String("monetization.currency_code", purchase.CurrencyCode),
			MonetizationProviderKey.String(purchase.PaymentProvider),
		),
	)

	return ctx, span
}

// PurchaseResult is a purchase result
type PurchaseResult struct {
	OrderID    string
	SKUID      string
	PriceUSD   float64
	Success    bool
	FailReason string
	TaxUSD     float64
	Country    string
}

// CompletePurchase completes a purchase
func (t *GameTracer) CompletePurchase(ctx context.Context, result PurchaseResult) {
	span := trace.SpanFromContext(ctx)
	if span != nil {
		if result.Success {
			span.SetName(EventMonetizationPurchaseSuccess)
			span.SetStatus(codes.Ok, "Purchase completed successfully")
			span.SetAttributes(
				attribute.Float64("monetization.tax_usd", result.TaxUSD),
				attribute.String("monetization.country", result.Country),
			)

			// Record revenue
			t.metrics.RevenueTotal.Add(ctx, result.PriceUSD, metric.WithAttributes(
				MonetizationSKUKey.String(result.SKUID),
				attribute.String("country", result.Country),
			))
		} else {
			span.SetName(EventMonetizationPurchaseFail)
			span.SetStatus(codes.Error, fmt.Sprintf("Purchase failed: %s", result.FailReason))
			span.SetAttributes(
				attribute.String("monetization.fail_reason", result.FailReason),
			)
		}

		span.End()
	}
}

// === Ad system ===

// AdImpressionRequest is an ad impression request
type AdImpressionRequest struct {
	UserID        string
	AdNetwork     string
	PlacementID   string
	AdFormat      string // rewarded/interstitial/banner/native
	PlacementType string // between_waves/revive/booster/double_reward
	EcpmUSD       float64
	RevenueUSD    float64
}

// TrackAdImpression tracks an ad impression
func (t *GameTracer) TrackAdImpression(ctx context.Context, req AdImpressionRequest) {
	ctx, span := t.tracer.Start(ctx, EventAdImpression,
		trace.WithAttributes(
			GameUserIDKey.String(req.UserID),
			AdNetworkKey.String(req.AdNetwork),
			AdPlacementKey.String(req.PlacementID),
			AdFormatKey.String(req.AdFormat),
			attribute.String("ad.placement_type", req.PlacementType),
			AdEcpmKey.Float64(req.EcpmUSD),
			AdRevenueKey.Float64(req.RevenueUSD),
		),
	)
	defer span.End()

	// Record ad metrics
	t.metrics.AdImpressions.Add(ctx, 1, metric.WithAttributes(
		AdNetworkKey.String(req.AdNetwork),
		AdPlacementKey.String(req.PlacementID),
		AdFormatKey.String(req.AdFormat),
	))

	if req.RevenueUSD > 0 {
		t.metrics.AdRevenue.Add(ctx, req.RevenueUSD, metric.WithAttributes(
			AdNetworkKey.String(req.AdNetwork),
			AdPlacementKey.String(req.PlacementID),
		))
	}
}

// === Performance monitoring ===

// PerformanceMetrics holds performance metrics
type PerformanceMetrics struct {
	UserID     string
	FPS        float64
	MemoryMB   float64
	CPULoad    float64
	RTTMs      float64
	JitterMs   float64
	PacketLoss float64
}

// RecordPerformance records performance metrics
func (t *GameTracer) RecordPerformance(ctx context.Context, perf PerformanceMetrics) {
	// Record client FPS
	if perf.FPS > 0 {
		t.metrics.ClientFPS.Record(ctx, perf.FPS, metric.WithAttributes(
			GameUserIDKey.String(perf.UserID),
		))
	}

	// Record memory usage
	if perf.MemoryMB > 0 {
		t.metrics.MemoryUsage.Record(ctx, perf.MemoryMB, metric.WithAttributes(
			GameUserIDKey.String(perf.UserID),
		))
	}

	// Record network latency
	if perf.RTTMs > 0 {
		t.metrics.NetworkLatency.Record(ctx, perf.RTTMs, metric.WithAttributes(
			GameUserIDKey.String(perf.UserID),
		))
	}
}

// === Error tracking ===

// CrashEvent is a crash event
type CrashEvent struct {
	UserID     string
	SessionID  string
	StackHash  string
	SignalCode string
	Scene      string
	DeviceID   string
}

// TrackCrash tracks a crash
func (t *GameTracer) TrackCrash(ctx context.Context, crash CrashEvent) {
	ctx, span := t.tracer.Start(ctx, EventErrorCrash,
		trace.WithAttributes(
			GameUserIDKey.String(crash.UserID),
			GameSessionIDKey.String(crash.SessionID),
			ErrorStackHashKey.String(crash.StackHash),
			ErrorSignalKey.String(crash.SignalCode),
			ErrorSceneKey.String(crash.Scene),
		),
	)
	defer span.End()

	span.SetStatus(codes.Error, "Application crash")

	t.metrics.CrashCounter.Add(ctx, 1, metric.WithAttributes(
		ErrorSceneKey.String(crash.Scene),
		attribute.String("device_id", crash.DeviceID),
	))
}

// === Tower defense specific events ===

// TowerBuildRequest is a tower build request
type TowerBuildRequest struct {
	UserID    string
	LevelID   string
	TowerID   string
	TowerType string
	PosX      int
	PosY      int
	Cost      float64
	WaveIndex int
}

// TrackTowerBuild tracks a tower build
func (t *GameTracer) TrackTowerBuild(ctx context.Context, req TowerBuildRequest) {
	ctx, span := t.tracer.Start(ctx, EventTDTowerBuild,
		trace.WithAttributes(
			GameUserIDKey.String(req.UserID),
			ProgressionLevelIDKey.String(req.LevelID),
			TDTowerIDKey.String(req.TowerID),
			TDTowerTypeKey.String(req.TowerType),
			TDTowerPosXKey.Int(req.PosX),
			TDTowerPosYKey.Int(req.PosY),
			TDTowerCostKey.Float64(req.Cost),
			ProgressionWaveKey.Int(req.WaveIndex),
		),
	)
	defer span.End()

	t.metrics.TDTowerBuildCounter.Add(ctx, 1, metric.WithAttributes(
		TDTowerTypeKey.String(req.TowerType),
		ProgressionLevelIDKey.String(req.LevelID),
	))
}

// TowerUpgradeRequest is a tower upgrade request
type TowerUpgradeRequest struct {
	UserID    string
	LevelID   string
	TowerID   string
	TowerType string
	FromLevel int
	ToLevel   int
	Cost      float64
	WaveIndex int
}

// TrackTowerUpgrade tracks a tower upgrade
func (t *GameTracer) TrackTowerUpgrade(ctx context.Context, req TowerUpgradeRequest) {
	ctx, span := t.tracer.Start(ctx, EventTDTowerUpgrade,
		trace.WithAttributes(
			GameUserIDKey.String(req.UserID),
			ProgressionLevelIDKey.String(req.LevelID),
			TDTowerIDKey.String(req.TowerID),
			TDTowerTypeKey.String(req.TowerType),
			attribute.Int("td.from_level", req.FromLevel),
			attribute.Int("td.to_level", req.ToLevel),
			TDTowerCostKey.Float64(req.Cost),
			ProgressionWaveKey.Int(req.WaveIndex),
		),
	)
	defer span.End()

	t.metrics.TDTowerUpgradeCounter.Add(ctx, 1, metric.WithAttributes(
		TDTowerTypeKey.String(req.TowerType),
		ProgressionLevelIDKey.String(req.LevelID),
	))
}

// === Gacha system ===

// GachaPullRequest is a gacha pull request
type GachaPullRequest struct {
	UserID      string
	PoolID      string
	Pulls       int
	Rarity      string
	PityCounter int
	ItemIDs     []string
}

// TrackGachaPull tracks a gacha pull
func (t *GameTracer) TrackGachaPull(ctx context.Context, req GachaPullRequest) {
	ctx, span := t.tracer.Start(ctx, EventGachaPull,
		trace.WithAttributes(
			GameUserIDKey.String(req.UserID),
			GachaPoolIDKey.String(req.PoolID),
			GachaPullsKey.Int(req.Pulls),
			GachaRarityKey.String(req.Rarity),
			GachaPityCounterKey.Int(req.PityCounter),
		),
	)
	defer span.End()

	t.metrics.GachaPullCounter.Add(ctx, int64(req.Pulls), metric.WithAttributes(
		GachaPoolIDKey.String(req.PoolID),
		GachaRarityKey.String(req.Rarity),
	))
}
