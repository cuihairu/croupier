package telemetry

import (
	"fmt"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"reflect"
)

// Game business Semantic Conventions (based on events.yaml and metrics.yaml)
const (
	// Basic game attributes
	GameIDKey        = attribute.Key("game.id")
	GameUserIDKey    = attribute.Key("game.user_id") // pseudonymous
	GameSessionIDKey = attribute.Key("game.session_id")
	GamePlatformKey  = attribute.Key("game.platform") // ios/android/windows...
	GameRegionKey    = attribute.Key("game.region")
	GameTypeKey      = attribute.Key("game.type")       // maps to game_types.yaml
	GameGenreKey     = attribute.Key("game.genre_code") // maps to taxonomy.yaml
	GameVersionKey   = attribute.Key("game.app_version")

	// Session attributes
	SessionEntryPointKey = attribute.Key("session.entry_point")
	SessionCauseEndKey   = attribute.Key("session.cause_end") // normal/crash/disconnect/quit
	SessionDurationKey   = attribute.Key("session.duration_ms")

	// Level/progression attributes
	ProgressionLevelIDKey    = attribute.Key("progression.level_id")
	ProgressionChapterIDKey  = attribute.Key("progression.chapter_id")
	ProgressionWaveKey       = attribute.Key("progression.wave_index")
	ProgressionDifficultyKey = attribute.Key("progression.difficulty")
	ProgressionStarsKey      = attribute.Key("progression.stars")
	ProgressionRetriesKey    = attribute.Key("progression.retries")

	// Match attributes
	MatchIDKey        = attribute.Key("match.id")
	MatchModeKey      = attribute.Key("match.mode")       // pve/pvp/ranked...
	MatchResultKey    = attribute.Key("match.result")     // win/lose/draw/abandon
	MatchQueueTypeKey = attribute.Key("match.queue_type") // solo/duo/squad...
	MatchMapIDKey     = attribute.Key("match.map_id")
	MatchDurationKey  = attribute.Key("match.duration_ms")

	// Economy system
	EconomyCurrencyKey     = attribute.Key("economy.currency")
	EconomyCurrencyKindKey = attribute.Key("economy.currency_kind") // soft/hard/real
	EconomyAmountKey       = attribute.Key("economy.amount")
	EconomySourceKey       = attribute.Key("economy.source") // kill_enemy/wave_bonus/quest/ad_reward
	EconomySinkKey         = attribute.Key("economy.sink")   // tower_build/tower_upgrade/ability

	// Monetization attributes
	MonetizationOrderIDKey  = attribute.Key("monetization.order_id")
	MonetizationSKUKey      = attribute.Key("monetization.sku_id")
	MonetizationPriceKey    = attribute.Key("monetization.price_usd")
	MonetizationProviderKey = attribute.Key("monetization.provider")

	// Ad system
	AdNetworkKey   = attribute.Key("ad.network")
	AdPlacementKey = attribute.Key("ad.placement_id")
	AdFormatKey    = attribute.Key("ad.format") // rewarded/interstitial/banner
	AdRevenueKey   = attribute.Key("ad.revenue_usd")
	AdEcpmKey      = attribute.Key("ad.ecpm_usd")

	// Performance attributes
	PerformanceFPSKey    = attribute.Key("performance.fps")
	PerformanceMemoryKey = attribute.Key("performance.memory_mb")
	PerformanceCPUKey    = attribute.Key("performance.cpu_load")
	NetworkRTTKey        = attribute.Key("network.rtt_ms")
	NetworkJitterKey     = attribute.Key("network.jitter_ms")
	NetworkPacketLossKey = attribute.Key("network.packet_loss")

	// Error attributes
	ErrorStackHashKey = attribute.Key("error.stack_hash")
	ErrorSceneKey     = attribute.Key("error.scene")
	ErrorSignalKey    = attribute.Key("error.signal_code")

	// Tower defense (TD) specific attributes
	TDTowerIDKey    = attribute.Key("td.tower_id")
	TDTowerTypeKey  = attribute.Key("td.tower_type")
	TDTowerPosXKey  = attribute.Key("td.pos_x")
	TDTowerPosYKey  = attribute.Key("td.pos_y")
	TDTowerCostKey  = attribute.Key("td.cost")
	TDTowerLevelKey = attribute.Key("td.tower_level")

	// Card games
	CardDeckIDKey    = attribute.Key("card.deck_id")
	CardArchetypeKey = attribute.Key("card.deck_archetype")
	CardIDKey        = attribute.Key("card.id")

	// Gacha system
	GachaPoolIDKey      = attribute.Key("gacha.pool_id")
	GachaPullsKey       = attribute.Key("gacha.pulls")
	GachaRarityKey      = attribute.Key("gacha.rarity")
	GachaPityCounterKey = attribute.Key("gacha.pity_counter")
)

// Event type constants (based on events.yaml)
const (
	EventSessionStart                = "session.start"
	EventSessionEnd                  = "session.end"
	EventUserRegister                = "user.register"
	EventUserLogin                   = "user.login"
	EventProgressionStart            = "progression.start"
	EventProgressionComplete         = "progression.complete"
	EventProgressionFail             = "progression.fail"
	EventMatchStart                  = "match.start"
	EventMatchEnd                    = "match.end"
	EventEconomyEarn                 = "economy.earn"
	EventEconomySpend                = "economy.spend"
	EventMonetizationPurchaseAttempt = "monetization.purchase_attempt"
	EventMonetizationPurchaseSuccess = "monetization.purchase_success"
	EventMonetizationPurchaseFail    = "monetization.purchase_fail"
	EventAdImpression                = "ad.impression"
	EventAdClick                     = "ad.click"
	EventAdReward                    = "ad.reward"
	EventGachaPull                   = "gacha.pull"
	EventErrorCrash                  = "error.crash"
	EventErrorANR                    = "error.anr"
	EventTDTowerBuild                = "td.tower.build"
	EventTDTowerUpgrade              = "td.tower.upgrade"
)

// GameMetrics is the game business metric collection (based on metrics.yaml)
type GameMetrics struct {
	// === User activity metrics ===
	DAU metric.Int64ObservableGauge // Daily active users
	WAU metric.Int64ObservableGauge // Weekly active users
	MAU metric.Int64ObservableGauge // Monthly active users

	UserLoginCounter    metric.Int64Counter // Login count
	UserRegisterCounter metric.Int64Counter // Registration count

	// === Retention metrics ===
	RetentionD1  metric.Float64ObservableGauge // Day-1 retention rate
	RetentionD7  metric.Float64ObservableGauge // 7-day retention rate
	RetentionD30 metric.Float64ObservableGauge // 30-day retention rate

	// === Session metrics ===
	SessionDuration metric.Float64Histogram // Session duration distribution
	SessionCounter  metric.Int64Counter     // Session count

	// === Monetization metrics ===
	RevenueTotal metric.Float64Counter         // Total revenue
	ARPU         metric.Float64ObservableGauge // Average revenue per user
	ARPPU        metric.Float64ObservableGauge // Average revenue per paying user
	PaymentRate  metric.Float64ObservableGauge // Paying user rate

	// Ad revenue
	AdRevenue     metric.Float64Counter         // Ad revenue
	AdImpressions metric.Int64Counter           // Ad impressions
	AdARPU        metric.Float64ObservableGauge // Ad ARPU

	// === Gameplay metrics ===
	// Level/progression
	LevelStartCounter    metric.Int64Counter           // Level starts
	LevelCompleteCounter metric.Int64Counter           // Level completions
	LevelFailCounter     metric.Int64Counter           // Level failures
	LevelCompletionRate  metric.Float64ObservableGauge // Level completion rate
	LevelRetries         metric.Float64Histogram       // Retry count distribution

	// Match system
	MatchStartCounter metric.Int64Counter           // Matches started
	MatchEndCounter   metric.Int64Counter           // Matches ended
	WinRate           metric.Float64ObservableGauge // Win rate
	MatchDuration     metric.Float64Histogram       // Match duration
	QueueTime         metric.Float64Histogram       // Matchmaking wait time

	// Economy system
	CurrencyEarn   metric.Float64Counter         // Currency earned
	CurrencySpend  metric.Float64Counter         // Currency spent
	EconomyBalance metric.Float64ObservableGauge // Earn/spend ratio

	// === Technical metrics ===
	ClientFPS      metric.Float64Histogram // Client FPS
	NetworkLatency metric.Float64Histogram // Network latency
	MemoryUsage    metric.Float64Histogram // Memory usage

	// Stability metrics
	CrashCounter       metric.Int64Counter           // Crash count
	ANRCounter         metric.Int64Counter           // ANR count
	CrashRate          metric.Float64ObservableGauge // Crash rate
	CrashFreeUsersRate metric.Float64ObservableGauge // Crash-free user rate

	// === Game-type specific metrics ===
	// Tower defense (TD)
	TDTowerBuildCounter   metric.Int64Counter           // Towers built
	TDTowerUpgradeCounter metric.Int64Counter           // Towers upgraded
	TDTowerUsageRate      metric.Float64ObservableGauge // Tower type usage rate
	TDUpgradeRate         metric.Float64ObservableGauge // Tower upgrade rate

	// Card games
	CardUsageRate      metric.Float64ObservableGauge // Card usage rate
	CardWinRate        metric.Float64ObservableGauge // Card win rate
	DeckArchetypeShare metric.Float64ObservableGauge // Deck archetype distribution

	// Gacha system
	GachaPullCounter metric.Int64Counter           // Gacha pulls
	GachaPityCounter metric.Float64ObservableGauge // Pity count
}

// NewGameMetrics creates a game metrics instance
func NewGameMetrics(meter metric.Meter) (*GameMetrics, error) {
	m := &GameMetrics{}

	type gaugeSpec struct {
		field string
		name  string
		desc  string
		unit  string
	}
	intGauges := []gaugeSpec{
		{"DAU", "game.users.daily_active", "Daily Active Users from events.yaml", "{users}"},
		{"WAU", "game.users.weekly_active", "Weekly Active Users", "{users}"},
		{"MAU", "game.users.monthly_active", "Monthly Active Users", "{users}"},
	}
	floatGauges := []gaugeSpec{
		{"RetentionD1", "game.users.retention_d1", "D1 retention", "1"},
		{"RetentionD7", "game.users.retention_d7", "D7 retention", "1"},
		{"RetentionD30", "game.users.retention_d30", "D30 retention", "1"},
		{"ARPU", "game.revenue.arpu", "Average revenue per user", "$"},
		{"ARPPU", "game.revenue.arppu", "Average revenue per paying user", "$"},
		{"PaymentRate", "game.revenue.payment_rate", "Paying user rate", "1"},
		{"AdARPU", "game.ad.arpu", "Ad revenue per user", "$"},
		{"LevelCompletionRate", "game.level.completion_rate", "Level completion rate", "1"},
		{"WinRate", "game.match.win_rate", "Match win rate", "1"},
		{"EconomyBalance", "game.economy.balance", "Economy earn/spend balance", "1"},
		{"CrashRate", "game.stability.crash_rate", "Crash rate", "1"},
		{"CrashFreeUsersRate", "game.stability.crash_free_users_rate", "Crash-free users rate", "1"},
		{"TDTowerUsageRate", "game.td.tower_usage_rate", "TD tower usage rate", "1"},
		{"TDUpgradeRate", "game.td.upgrade_rate", "TD tower upgrade rate", "1"},
		{"CardUsageRate", "game.card.usage_rate", "Card usage rate", "1"},
		{"CardWinRate", "game.card.win_rate", "Card win rate", "1"},
		{"DeckArchetypeShare", "game.card.deck_archetype_share", "Deck archetype share", "1"},
		{"GachaPityCounter", "game.gacha.pity_count", "Gacha pity count", "1"},
	}
	intCounters := []gaugeSpec{
		{"UserLoginCounter", "game.user.login.total", "Total user logins", "{logins}"},
		{"UserRegisterCounter", "game.user.register.total", "Total user registrations", "{users}"},
		{"SessionCounter", "game.session.total", "Total game sessions", "{sessions}"},
		{"AdImpressions", "game.ad.impressions.total", "Ad impressions", "{impressions}"},
		{"LevelStartCounter", "game.level.start.total", "Level starts", "{levels}"},
		{"LevelCompleteCounter", "game.level.complete.total", "Level completions", "{levels}"},
		{"LevelFailCounter", "game.level.fail.total", "Level failures", "{levels}"},
		{"MatchStartCounter", "game.match.start.total", "Matches started", "{matches}"},
		{"MatchEndCounter", "game.match.end.total", "Matches ended", "{matches}"},
		{"CrashCounter", "game.stability.crash.total", "Crashes", "{crashes}"},
		{"ANRCounter", "game.stability.anr.total", "Application not responding events", "{anrs}"},
		{"TDTowerBuildCounter", "game.td.tower_build.total", "TD towers built", "{towers}"},
		{"TDTowerUpgradeCounter", "game.td.tower_upgrade.total", "TD towers upgraded", "{towers}"},
		{"GachaPullCounter", "game.gacha.pull.total", "Gacha pulls", "{pulls}"},
	}
	floatCounters := []gaugeSpec{
		{"RevenueTotal", "game.revenue.total", "Total revenue", "$"},
		{"AdRevenue", "game.ad.revenue.total", "Ad revenue", "$"},
		{"CurrencyEarn", "game.economy.currency_earned", "Currency earned", "{currency}"},
		{"CurrencySpend", "game.economy.currency_spent", "Currency spent", "{currency}"},
	}
	histograms := []struct {
		field  string
		name   string
		desc   string
		unit   string
		bounds []float64
	}{
		{"SessionDuration", "game.session.duration", "Session duration distribution", "s", []float64{10, 60, 300, 600, 1800, 3600, 7200, 14400}},
		{"LevelRetries", "game.level.retries", "Level retry distribution", "{retries}", []float64{1, 2, 3, 5, 10, 20}},
		{"MatchDuration", "game.match.duration", "Match duration distribution", "s", []float64{30, 60, 180, 300, 600, 1200}},
		{"QueueTime", "game.match.queue_time", "Matchmaking wait distribution", "s", []float64{1, 5, 15, 30, 60, 120, 300}},
		{"ClientFPS", "game.tech.client_fps", "Client FPS distribution", "{fps}", []float64{15, 24, 30, 45, 60, 120, 240}},
		{"NetworkLatency", "game.tech.network_latency", "Network latency distribution", "ms", []float64{10, 50, 100, 200, 500, 1000, 30000, 60000}},
		{"MemoryUsage", "game.tech.memory_usage", "Memory usage distribution", "MB", []float64{128, 256, 512, 1024, 2048, 4096}},
	}

	// Unified error handling: return on any metric creation failure to avoid nil
	// interface fields causing runtime method-call panics (only 10 metrics were initialized before).
	for _, spec := range intGauges {
		g, err := meter.Int64ObservableGauge(spec.name,
			metric.WithDescription(spec.desc),
			metric.WithUnit(spec.unit))
		if err != nil {
			return nil, fmt.Errorf("create gauge %s: %w", spec.name, err)
		}
		setMetricField[metric.Int64ObservableGauge](m, spec.field, g)
	}
	for _, spec := range floatGauges {
		g, err := meter.Float64ObservableGauge(spec.name,
			metric.WithDescription(spec.desc),
			metric.WithUnit(spec.unit))
		if err != nil {
			return nil, fmt.Errorf("create gauge %s: %w", spec.name, err)
		}
		setMetricField[metric.Float64ObservableGauge](m, spec.field, g)
	}
	for _, spec := range intCounters {
		c, err := meter.Int64Counter(spec.name,
			metric.WithDescription(spec.desc),
			metric.WithUnit(spec.unit))
		if err != nil {
			return nil, fmt.Errorf("create counter %s: %w", spec.name, err)
		}
		setMetricField[metric.Int64Counter](m, spec.field, c)
	}
	for _, spec := range floatCounters {
		c, err := meter.Float64Counter(spec.name,
			metric.WithDescription(spec.desc),
			metric.WithUnit(spec.unit))
		if err != nil {
			return nil, fmt.Errorf("create counter %s: %w", spec.name, err)
		}
		setMetricField[metric.Float64Counter](m, spec.field, c)
	}
	for _, h := range histograms {
		hist, err := meter.Float64Histogram(h.name,
			metric.WithDescription(h.desc),
			metric.WithUnit(h.unit),
			metric.WithExplicitBucketBoundaries(h.bounds...))
		if err != nil {
			return nil, fmt.Errorf("create histogram %s: %w", h.name, err)
		}
		setMetricField[metric.Float64Histogram](m, h.field, hist)
	}
	return m, nil
}

// setMetricField writes a metric value by field name. NewGameMetrics creates metrics in bulk
// from spec tables; reflection assignment stays one-to-one with the struct declaration, avoiding 46 repeated assignments.
func setMetricField[T any](m *GameMetrics, name string, value T) {
	rv := reflect.ValueOf(m).Elem()
	f := rv.FieldByName(name)
	if !f.IsValid() || !f.CanSet() {
		// panic-ok: spec table drifting from struct declarations is a development error; fail fast
		// (CR-FIX-22 exemption list).
		panic(fmt.Sprintf("telemetry: unknown GameMetrics field %q", name))
	}
	vt := reflect.ValueOf(value)
	// All GameMetrics fields are metric interfaces; in reflect semantics, for an interface
	// target AssignableTo and Implements are equivalent, so "implements but not assignable"
	// cannot occur (the old Convert branch was dead code). Collapse to a single assignability
	// check: a spec/struct drift is a development error and panics. panic-ok: init-time spec
	// table invariant (CR-FIX-22 exemption list).
	if !vt.Type().AssignableTo(f.Type()) {
		panic(fmt.Sprintf("telemetry: value for field %s does not implement %s", name, f.Type()))
	}
	f.Set(vt)
}
