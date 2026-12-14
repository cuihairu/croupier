package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/analytics/contract"
	"github.com/cuihairu/croupier/internal/helper"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

func behaviorAnalytics(ctx context.Context, svcCtx *svc.ServiceContext, req *BehaviorRequest) (*BehaviorResponse, error) {
	if svcCtx.BehaviorModel == nil {
		return nil, errors.New("behavior analytics unavailable")
	}
	if req == nil {
		return nil, errors.New("缺少请求参数")
	}

	start, end, err := helper.NormalizeDateRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}

	events, sample, err := scanBehaviorEvents(ctx, svcCtx, req.GameId, req.Env, start, end, nil, 1000)
	if err != nil {
		return nil, err
	}

	segments := breakdownBySegment(events)
	heatmap := breakdownByTime(events, start, end)

	return &BehaviorResponse{
		TopActions: topMapPairs(segments.Actions, 20),
		UserFlows: map[string]interface{}{
			"regions":   topMapPairs(segments.Regions, 10),
			"platforms": topMapPairs(segments.Platforms, 10),
		},
		HeatMap: map[string]interface{}{
			"points": heatmap,
		},
		Sample: sample.disclosed(),
	}, nil
}

func behaviorEvents(ctx context.Context, svcCtx *svc.ServiceContext, req *BehaviorEventsRequest) (*BehaviorEventsResponse, error) {
	if svcCtx.BehaviorModel == nil {
		return nil, errors.New("analytics model unavailable")
	}
	if req == nil {
		return nil, errors.New("缺少请求参数")
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}

	start, end, err := helper.NormalizeDateRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}

	opts := model.BehaviorEventOptions{
		PaginationOptions: model.NewPagination(1, limit),
		GameID:            svc.ResolveGameID(ctx, req.GameId),
		Env:               svc.ResolveEnv(ctx, req.Env),
		EventType:         strings.TrimSpace(req.EventType),
		StartTime:         start,
		EndTime:           end,
	}

	events, total, err := svcCtx.BehaviorModel.ListEvents(ctx, opts)
	if err != nil {
		return nil, err
	}

	items := make([]BehaviorEvent, 0, len(events))
	for i := range events {
		ev := events[i]
		var payload interface{} = map[string]interface{}{}
		if ev.Data != nil {
			payload = map[string]interface{}(ev.Data)
		}
		items = append(items, BehaviorEvent{
			EventType: ev.EventType,
			UserId:    ev.UserID,
			Data:      payload,
			Timestamp: helper.FormatTimestamp(ev.OccurredAt),
		})
	}

	return &BehaviorEventsResponse{
		Items: items,
		Total: int(total),
	}, nil
}

func behaviorAdoption(ctx context.Context, svcCtx *svc.ServiceContext, req *BehaviorAdoptionRequest) (*BehaviorAdoptionResponse, error) {
	if svcCtx.BehaviorModel == nil {
		return nil, errors.New("behavior analytics unavailable")
	}
	if req == nil {
		return nil, errors.New("缺少请求参数")
	}

	gameID := svc.ResolveGameID(ctx, req.GameId)
	env := svc.ResolveEnv(ctx, req.Env)
	items, err := svcCtx.BehaviorModel.ListFeatureAdoptions(ctx, gameID, env)
	if err != nil {
		return nil, err
	}

	features := make([]FeatureAdoption, 0, len(items))
	for _, item := range items {
		if req.Feature != "" && !strings.EqualFold(item.Feature, req.Feature) {
			continue
		}
		features = append(features, FeatureAdoption{
			Feature:      item.Feature,
			Users:        item.Users,
			AdoptionRate: item.AdoptionRate,
			Frequency:    item.Frequency,
		})
	}

	return &BehaviorAdoptionResponse{
		Features: features,
	}, nil
}

func behaviorAdoptionBreakdown(ctx context.Context, svcCtx *svc.ServiceContext, req *BehaviorAdoptionBreakdownRequest) (*BehaviorAdoptionBreakdownResponse, error) {
	if svcCtx.BehaviorModel == nil {
		return nil, errors.New("behavior analytics unavailable")
	}
	if req == nil {
		return nil, errors.New("缺少请求参数")
	}
	if strings.TrimSpace(req.Feature) == "" {
		return nil, errors.New("feature 参数不能为空")
	}

	gameID := svc.ResolveGameID(ctx, req.GameId)
	env := svc.ResolveEnv(ctx, req.Env)
	feature := strings.TrimSpace(req.Feature)

	start, end, err := helper.NormalizeDateRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}

	events, sample, err := scanBehaviorEvents(ctx, svcCtx, gameID, env, start, end, []string{feature}, 1000)
	if err != nil {
		return nil, err
	}

	segment := breakdownBySegment(events)
	series := breakdownByTime(events, start, end)

	return &BehaviorAdoptionBreakdownResponse{
		BySegment: map[string]interface{}{
			"totalUsers": segment.TotalUsers,
			"regions":    segment.Regions,
			"platforms":  segment.Platforms,
			"roles":      segment.Roles,
		},
		ByTime: map[string]interface{}{
			"intervals": series,
			"range": map[string]string{
				"start": helper.FormatTimestamp(start),
				"end":   helper.FormatTimestamp(end),
			},
		},
		Sample: sample.disclosed(),
	}, nil
}

func behaviorFunnel(ctx context.Context, svcCtx *svc.ServiceContext, req *BehaviorFunnelRequest) (*BehaviorFunnelResponse, error) {
	if svcCtx.BehaviorModel == nil {
		return nil, errors.New("behavior analytics unavailable")
	}
	if req == nil {
		return nil, errors.New("缺少请求参数")
	}

	// DATA-038: resolve the quest preset (or explicit steps) + optional
	// entity grouping and conversion window.
	steps := req.Steps
	entityProp := strings.TrimSpace(req.EntityProp)
	if p := strings.ToLower(strings.TrimSpace(req.Preset)); p != "" {
		switch p {
		case "quest":
			if len(steps) == 0 {
				steps = contract.QuestFunnelSteps()
			}
			if entityProp == "" {
				entityProp = contract.QuestEntityProp
			}
		default:
			return nil, fmt.Errorf("unsupported funnel preset %q (supported: quest)", req.Preset)
		}
	}
	if len(steps) == 0 {
		return nil, errors.New("需要至少一个漏斗步骤")
	}
	if req.WindowMinutes < 0 {
		return nil, errors.New("转化窗口不能为负")
	}

	canonicalSteps := make([]string, 0, len(steps))
	seen := map[string]struct{}{}
	for _, step := range steps {
		step = strings.TrimSpace(step)
		if step == "" {
			continue
		}
		if _, ok := seen[strings.ToLower(step)]; ok {
			continue
		}
		seen[strings.ToLower(step)] = struct{}{}
		canonicalSteps = append(canonicalSteps, step)
	}
	steps = canonicalSteps
	if len(steps) == 0 {
		return nil, errors.New("漏斗步骤不能为空")
	}

	start, end, err := helper.NormalizeDateRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}

	events, sample, err := scanBehaviorEvents(ctx, svcCtx, req.GameId, req.Env, start, end, nil, 1000)
	if err != nil {
		return nil, err
	}

	// DATA-038 (D9): distinguish "the step happened for 0 users" from "this
	// event name never occurred in the window" (missing instrumentation).
	observedByStep := make(map[string]int, len(steps))
	stepLookup := make(map[string]int, len(steps))
	for i, step := range steps {
		stepLookup[strings.ToLower(step)] = i
	}
	for _, ev := range events {
		if idx, ok := stepLookup[strings.ToLower(strings.TrimSpace(ev.EventType))]; ok {
			observedByStep[steps[idx]]++
		}
	}

	maxWindow := time.Duration(req.WindowMinutes) * time.Minute
	type chainKey struct {
		user   string
		entity string
	}
	grouped := make(map[chainKey][]model.BehaviorEvent)
	unattributed := 0
	for _, ev := range events {
		if _, ok := stepLookup[strings.ToLower(strings.TrimSpace(ev.EventType))]; !ok {
			continue
		}
		user := strings.TrimSpace(ev.UserID)
		if user == "" {
			continue
		}
		entity := ""
		if entityProp != "" {
			entity = funnelEntityValue(ev.Data[entityProp])
			if entity == "" {
				// The event belongs to a step but cannot be attributed to an
				// entity (e.g. quest_id omitted). Exclude it from the chain and
				// disclose it rather than merging every quest into one bucket.
				unattributed++
				continue
			}
		}
		key := chainKey{user: user, entity: entity}
		grouped[key] = append(grouped[key], ev)
	}
	for key := range grouped {
		list := grouped[key]
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].OccurredAt.Before(list[j].OccurredAt)
		})
		grouped[key] = list
	}

	stepCounts := make([]int, len(steps))
	var missingSteps []string
	for _, step := range steps {
		if observedByStep[step] == 0 {
			missingSteps = append(missingSteps, step)
		}
	}

	// Entity-level reconciliation table (sorted by entity name) so each
	// quest's started/completed counts can be checked against raw events.
	type entityAgg struct {
		started   int
		completed int
	}
	byEntity := make(map[string]*entityAgg)
	for key, list := range grouped {
		agg := &entityAgg{}
		if entityProp != "" {
			if _, exists := byEntity[key.entity]; !exists {
				byEntity[key.entity] = &entityAgg{}
			}
			agg = byEntity[key.entity]
		}
		progress := 0
		var firstAt time.Time
		for _, ev := range list {
			if progress >= len(steps) {
				break
			}
			if !strings.EqualFold(strings.TrimSpace(ev.EventType), steps[progress]) {
				continue
			}
			if progress > 0 && maxWindow > 0 && ev.OccurredAt.Sub(firstAt) > maxWindow {
				// Late completion outside the conversion window does not
				// advance the chain.
				continue
			}
			if progress == 0 {
				firstAt = ev.OccurredAt
				agg.started++
			}
			progress++
			stepCounts[progress-1]++
			if progress == len(steps) {
				agg.completed++
			}
		}
	}

	responseSteps := make([]FunnelStep, len(steps))
	for i, step := range steps {
		count := stepCounts[i]
		fs := FunnelStep{
			Step:           step,
			Users:          count,
			ObservedEvents: observedByStep[step],
			State:          "ok",
		}
		switch {
		case observedByStep[step] == 0:
			// DATA-038: the step's event was never emitted in the window.
			// Report it as missing instead of 0 users / 0% drop-off.
			fs.State = "missing"
			fs.MissingReason = fmt.Sprintf("no %s events observed in window", step)
		case i == 0 && len(grouped) == 0:
			fs.State = "no_data"
			fs.MissingReason = "no users entered the funnel in window"
		case i == 0:
			// First step always accounts for 100% of entrants.
			conv := roundPercentage(1)
			drop := roundPercentage(0)
			fs.ConversionRate = &conv
			fs.DropOffRate = &drop
		case responseSteps[i-1].State != "ok" || stepCounts[i-1] == 0:
			// Either the immediately preceding step is missing instrumentation
			// (so step-to-step conversion is undefined) or it had zero users
			// (everyone dropped off, so conversion is undefined, NOT 0% drop-off).
			if responseSteps[i-1].State == "missing" {
				fs.State = "unavailable"
				fs.MissingReason = "previous step event missing in window"
			} else {
				fs.State = "no_data"
				fs.MissingReason = "previous step had no users"
			}
		default:
			prev := stepCounts[i-1]
			conv := roundPercentage(float64(count) / float64(prev))
			drop := roundPercentage(1 - float64(count)/float64(prev))
			fs.ConversionRate = &conv
			fs.DropOffRate = &drop
		}
		responseSteps[i] = fs
	}

	var entities []FunnelEntity
	if entityProp != "" {
		names := make([]string, 0, len(byEntity))
		for name := range byEntity {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			agg := byEntity[name]
			var overall *float64
			if agg.started > 0 && stepCounts[0] > 0 && responseSteps[len(steps)-1].State == "ok" {
				v := roundPercentage(float64(agg.completed) / float64(agg.started))
				overall = &v
			}
			entities = append(entities, FunnelEntity{
				Entity:            name,
				StartedUsers:      agg.started,
				CompletedUsers:    agg.completed,
				OverallConversion: overall,
			})
		}
	}

	return &BehaviorFunnelResponse{
		Steps:              responseSteps,
		Sample:             sample.disclosed(),
		EntityProp:         entityProp,
		WindowMinutes:      req.WindowMinutes,
		MissingSteps:       missingSteps,
		UnattributedEvents: unattributed,
		Entities:           entities,
	}, nil
}

// funnelEntityValue reads an entity id from an event's props, accepting
// strings and numbers (quest_id is commonly an integer id in games).
func funnelEntityValue(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == math.Trunc(x) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case json.Number:
		return strings.TrimSpace(x.String())
	default:
		return ""
	}
}

func behaviorPaths(ctx context.Context, svcCtx *svc.ServiceContext, req *BehaviorPathsRequest) (*BehaviorPathsResponse, error) {
	if svcCtx.BehaviorModel == nil {
		return nil, errors.New("behavior analytics unavailable")
	}
	if req == nil {
		return nil, errors.New("缺少请求参数")
	}

	depth := req.Depth
	if depth <= 0 {
		depth = 5
	}
	if depth > 10 {
		depth = 10
	}

	start, end, err := helper.NormalizeDateRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}

	events, sample, err := scanBehaviorEvents(ctx, svcCtx, req.GameId, req.Env, start, end, nil, 1000)
	if err != nil {
		return nil, err
	}

	paths := buildPaths(events, depth)

	return &BehaviorPathsResponse{
		Paths: map[string]interface{}{
			"depth":  depth,
			"items":  paths,
			"total":  len(paths),
			"sample": sample.disclosed(),
			"range": map[string]interface{}{
				"start": helper.FormatTimestamp(start),
				"end":   helper.FormatTimestamp(end),
			},
		},
	}, nil
}

// Helper types and functions for behavior analytics

type segmentSummary struct {
	TotalUsers int
	Regions    map[string]int
	Platforms  map[string]int
	Roles      map[string]int
	Actions    map[string]int
}

type pathNode struct {
	Count    int
	Children map[string]*pathNode
}

func breakdownBySegment(events []model.BehaviorEvent) segmentSummary {
	uniqueUsers := make(map[string]struct{})
	regions := make(map[string]int)
	platforms := make(map[string]int)
	roles := make(map[string]int)
	actions := make(map[string]int)

	for _, event := range events {
		user := strings.TrimSpace(event.UserID)
		if user == "" {
			continue
		}
		if _, exists := uniqueUsers[user]; !exists {
			uniqueUsers[user] = struct{}{}
		}
		meta := map[string]interface{}(event.Data)
		if region, ok := metaValue(meta, "region"); ok {
			regions[region]++
		}
		if platform, ok := metaValue(meta, "platform"); ok {
			platforms[platform]++
		}
		if role, ok := metaValue(meta, "role"); ok {
			roles[role]++
		}
		if step := strings.TrimSpace(event.EventType); step != "" {
			actions[step]++
		}
	}

	return segmentSummary{
		TotalUsers: len(uniqueUsers),
		Regions:    regions,
		Platforms:  platforms,
		Roles:      roles,
		Actions:    actions,
	}
}

type timeSeriesPoint struct {
	Timestamp string `json:"timestamp"`
	Count     int    `json:"count"`
}

func breakdownByTime(events []model.BehaviorEvent, start, end time.Time) []timeSeriesPoint {
	if len(events) == 0 {
		return []timeSeriesPoint{}
	}
	if start.IsZero() {
		start = events[len(events)-1].OccurredAt
	}
	if end.IsZero() {
		end = events[0].OccurredAt
	}
	if end.Before(start) {
		start, end = end, start
	}

	interval := 24 * time.Hour
	totalDuration := end.Sub(start)
	if totalDuration <= 7*24*time.Hour {
		interval = 6 * time.Hour
	} else if totalDuration >= 60*24*time.Hour {
		interval = 24 * time.Hour
	}

	points := make([]timeSeriesPoint, 0, int(totalDuration/interval)+1)
	buckets := make(map[int]int)

	for _, ev := range events {
		if ev.OccurredAt.Before(start) || ev.OccurredAt.After(end) {
			continue
		}
		offset := int(ev.OccurredAt.Sub(start) / interval)
		buckets[offset]++
	}

	for ts := start; ts.Before(end) || ts.Equal(end); ts = ts.Add(interval) {
		offset := int(ts.Sub(start) / interval)
		points = append(points, timeSeriesPoint{
			Timestamp: helper.FormatTimestamp(ts),
			Count:     buckets[offset],
		})
	}
	return points
}

func topMapPairs(m map[string]int, limit int) []map[string]interface{} {
	type pair struct {
		Key   string
		Value int
	}
	list := make([]pair, 0, len(m))
	for k, v := range m {
		if strings.TrimSpace(k) == "" || v <= 0 {
			continue
		}
		list = append(list, pair{Key: k, Value: v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Value == list[j].Value {
			return list[i].Key < list[j].Key
		}
		return list[i].Value > list[j].Value
	})
	if len(list) > limit {
		list = list[:limit]
	}
	results := make([]map[string]interface{}, 0, len(list))
	for _, item := range list {
		results = append(results, map[string]interface{}{
			"label": item.Key,
			"value": item.Value,
		})
	}
	return results
}

func groupEventsByUserForFunnel(events []model.BehaviorEvent, filterSteps []string) map[string][]model.BehaviorEvent {
	stepSet := make(map[string]struct{}, len(filterSteps))
	for _, step := range filterSteps {
		stepSet[strings.ToLower(step)] = struct{}{}
	}

	grouped := make(map[string][]model.BehaviorEvent)
	for _, ev := range events {
		user := strings.TrimSpace(ev.UserID)
		if user == "" {
			continue
		}
		if _, ok := stepSet[strings.ToLower(ev.EventType)]; !ok {
			continue
		}
		grouped[user] = append(grouped[user], ev)
	}

	for user := range grouped {
		list := grouped[user]
		sort.Slice(list, func(i, j int) bool {
			return list[i].OccurredAt.Before(list[j].OccurredAt)
		})
		grouped[user] = list
	}
	return grouped
}

func roundPercentage(value float64) float64 {
	return math.Round(value*10000) / 100
}

func buildPaths(events []model.BehaviorEvent, depth int) []map[string]interface{} {
	byUser := groupEventsByUserForPaths(events)
	root := &pathNode{Children: map[string]*pathNode{}}

	for _, list := range byUser {
		// groupEventsByUserForPaths only creates entries on append, so each
		// user's list is guaranteed non-empty; the empty-list branch is
		// unreachable and has been removed.
		sequence := make([]string, 0, len(list))
		for _, ev := range list {
			name := strings.TrimSpace(ev.EventType)
			if name == "" {
				continue
			}
			sequence = append(sequence, name)
		}
		if len(sequence) == 0 {
			continue
		}
		addSequence(root, sequence, depth)
	}

	results := make([]map[string]interface{}, 0, 64)
	walkPaths(root, []string{}, &results, depth)

	sort.Slice(results, func(i, j int) bool {
		if results[i]["count"].(int) == results[j]["count"].(int) {
			return strings.Join(results[i]["path"].([]string), ">") < strings.Join(results[j]["path"].([]string), ">")
		}
		return results[i]["count"].(int) > results[j]["count"].(int)
	})

	if len(results) > 50 {
		results = results[:50]
	}
	return results
}

func groupEventsByUserForPaths(events []model.BehaviorEvent) map[string][]model.BehaviorEvent {
	grouped := make(map[string][]model.BehaviorEvent)
	for _, ev := range events {
		user := strings.TrimSpace(ev.UserID)
		if user == "" {
			continue
		}
		grouped[user] = append(grouped[user], ev)
	}

	for user := range grouped {
		list := grouped[user]
		sort.Slice(list, func(i, j int) bool {
			return list[i].OccurredAt.Before(list[j].OccurredAt)
		})
		grouped[user] = list
	}
	return grouped
}

func addSequence(root *pathNode, sequence []string, depth int) {
	node := root
	for i := 0; i < len(sequence) && i < depth; i++ {
		step := sequence[i]
		if node.Children == nil {
			node.Children = make(map[string]*pathNode)
		}
		child, ok := node.Children[step]
		if !ok {
			child = &pathNode{Children: map[string]*pathNode{}}
			node.Children[step] = child
		}
		child.Count++
		node = child
	}
}

func walkPaths(node *pathNode, prefix []string, acc *[]map[string]interface{}, depth int) {
	for label, child := range node.Children {
		path := append(prefix, label)
		entry := map[string]interface{}{
			"path":  append([]string{}, path...),
			"count": child.Count,
		}
		*acc = append(*acc, entry)
		if len(path) < depth {
			walkPaths(child, path, acc, depth)
		}
	}
}

func metaValue(meta map[string]interface{}, key string) (string, bool) {
	if meta == nil {
		return "", false
	}
	if val, ok := meta[key]; ok {
		v := strings.TrimSpace(stringify(val))
		if v != "" {
			return v, true
		}
	}
	return "", false
}

func stringify(val interface{}) string {
	switch v := val.(type) {
	case string:
		return v
	default:
		return fmt.Sprintf("%v", v)
	}
}
