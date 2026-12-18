package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type channelMonitorV2Repository struct{ db *sql.DB }

func NewChannelMonitorV2Repository(db *sql.DB) service.ChannelMonitorV2Repository {
	return &channelMonitorV2Repository{db: db}
}

func (r *channelMonitorV2Repository) GetConfig(ctx context.Context) (*service.ChannelMonitorV2Config, error) {
	var cfg service.ChannelMonitorV2Config
	var platforms, thresholds []byte
	err := r.db.QueryRowContext(ctx, `
		SELECT version, enabled, refresh_interval_seconds, platforms, group_ids,
		       COALESCE(ignored_error_categories, '{}'),
		       COALESCE(health_thresholds, '{}'::jsonb),
		       updated_at, updated_by
		FROM channel_monitor_v2_config WHERE id = 1`).Scan(
		&cfg.Version, &cfg.Enabled, &cfg.RefreshIntervalSeconds, &platforms,
		pq.Array(&cfg.GroupIDs), pq.Array(&cfg.IgnoredErrorCategories),
		&thresholds,
		&cfg.UpdatedAt, &cfg.UpdatedBy,
	)
	if err != nil {
		return nil, fmt.Errorf("get channel monitor v2 config: %w", err)
	}
	if err := json.Unmarshal(platforms, &cfg.Platforms); err != nil {
		return nil, fmt.Errorf("decode channel monitor v2 platforms: %w", err)
	}
	if cfg.IgnoredErrorCategories == nil {
		cfg.IgnoredErrorCategories = []string{}
	}
	cfg.HealthThresholds = service.DefaultChannelMonitorV2HealthThresholds()
	if len(thresholds) > 0 {
		_ = json.Unmarshal(thresholds, &cfg.HealthThresholds)
	}
	cfg.HealthThresholds = service.NormalizeChannelMonitorV2HealthThresholds(cfg.HealthThresholds)
	return &cfg, nil
}

func (r *channelMonitorV2Repository) UpdateConfig(ctx context.Context, cfg service.ChannelMonitorV2Config, expectedVersion int) (*service.ChannelMonitorV2Config, error) {
	platforms, err := json.Marshal(cfg.Platforms)
	if err != nil {
		return nil, err
	}
	if cfg.IgnoredErrorCategories == nil {
		cfg.IgnoredErrorCategories = []string{}
	}
	cfg.HealthThresholds = service.NormalizeChannelMonitorV2HealthThresholds(cfg.HealthThresholds)
	thresholds, err := json.Marshal(cfg.HealthThresholds)
	if err != nil {
		return nil, err
	}
	var updated service.ChannelMonitorV2Config
	var raw, rawThresholds []byte
	err = r.db.QueryRowContext(ctx, `
		UPDATE channel_monitor_v2_config
		SET version = version + 1, enabled = $1, refresh_interval_seconds = $2,
		    platforms = $3, group_ids = $4, ignored_error_categories = $5,
		    health_thresholds = $6, updated_by = $7, updated_at = NOW()
		WHERE id = 1 AND version = $8
		RETURNING version, enabled, refresh_interval_seconds, platforms, group_ids,
		          COALESCE(ignored_error_categories, '{}'),
		          COALESCE(health_thresholds, '{}'::jsonb),
		          updated_at, updated_by`,
		cfg.Enabled, cfg.RefreshIntervalSeconds, platforms, pq.Array(cfg.GroupIDs),
		pq.Array(cfg.IgnoredErrorCategories), thresholds, cfg.UpdatedBy, expectedVersion,
	).Scan(&updated.Version, &updated.Enabled, &updated.RefreshIntervalSeconds, &raw,
		pq.Array(&updated.GroupIDs), pq.Array(&updated.IgnoredErrorCategories),
		&rawThresholds,
		&updated.UpdatedAt, &updated.UpdatedBy)
	if err == sql.ErrNoRows {
		return nil, service.ErrChannelMonitorV2ConfigConflict
	}
	if err != nil {
		return nil, fmt.Errorf("update channel monitor v2 config: %w", err)
	}
	if err := json.Unmarshal(raw, &updated.Platforms); err != nil {
		return nil, err
	}
	if updated.IgnoredErrorCategories == nil {
		updated.IgnoredErrorCategories = []string{}
	}
	updated.HealthThresholds = service.DefaultChannelMonitorV2HealthThresholds()
	_ = json.Unmarshal(rawThresholds, &updated.HealthThresholds)
	updated.HealthThresholds = service.NormalizeChannelMonitorV2HealthThresholds(updated.HealthThresholds)
	return &updated, nil
}

type channelMonitorV2Fact struct {
	BucketStart, Platform, GroupName, Model             string
	GroupID                                             int64
	Success, Errors, UpstreamAffected, UpstreamAttempts int64
	Input, Output, CacheCreation, CacheRead             int64
	TTFTSum, TTFTCount, DurationSum, DurationCount      int64
}

type channelMonitorV2Histogram struct {
	BucketStart, Platform, Model, Metric string
	GroupID, UserID                      int64
	UpperBound                           int64
	Count                                int64
}

func (r *channelMonitorV2Repository) GetDimensions(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config) (*service.ChannelMonitorV2Dimensions, error) {
	if channelMonitorV2RestrictedGroupScopeEmpty(filter, cfg) {
		return &service.ChannelMonitorV2Dimensions{
			Platforms: []service.ChannelMonitorV2Dimension{},
			Groups:    []service.ChannelMonitorV2GroupDimension{},
			Models:    []service.ChannelMonitorV2Dimension{},
		}, nil
	}
	coverage, err := r.loadCoverage(ctx, filter)
	if err != nil {
		return nil, err
	}
	// Catalog dimensions must stay independent of the currently selected
	// platform/group/model multi-select filters so pickers keep their full option set.
	// Time/coverage still come from the request filter; config scope (enabled platforms,
	// group allow-list, display-model collapse) still applies.
	catalogFilter := channelMonitorV2CatalogFilter(channelMonitorV2CommonCoverageFilter(filter, *coverage))
	platformCounts := map[string]int64{}
	type modelValue struct {
		platform string
		count    int64
	}
	// Model dimensions are platform-scoped; identical names can represent
	// different upstream models and must not share counts.
	modelCounts := map[string]modelValue{}
	type groupValue struct {
		name     string
		platform string
		count    int64
	}
	groupCounts := map[int64]groupValue{}
	for _, platform := range channelMonitorV2EnabledPlatforms(cfg) {
		platformCounts[platform] += 0
		for _, p := range cfg.Platforms {
			if p.Platform != platform || len(p.Models) == 0 {
				continue
			}
			for _, model := range p.Models {
				modelCounts[platform+"\x00"+model] = modelValue{platform: platform, count: 0}
			}
		}
	}
	groupInfo, err := r.loadChannelMonitorV2GroupInfo(ctx, configuredChannelMonitorV2GroupIDs(catalogFilter, cfg))
	if err != nil {
		return nil, err
	}
	for groupID, info := range groupInfo {
		groupCounts[groupID] = groupValue{name: info.name, platform: info.platform, count: 0}
	}
	for _, branch := range channelMonitorV2SourceBranches(catalogFilter, channelMonitorV2FamilyMetrics, coverage.DataThrough) {
		where, args, _ := channelMonitorV2BranchWhere(catalogFilter, cfg, "m", branch, false)
		query := `SELECT m.platform, COALESCE(g.name, ''), lower(COALESCE(NULLIF(TRIM(g.platform), ''), 'unknown')), m.group_id, m.model,
		                 SUM(m.success_requests + m.error_requests)
		          FROM ` + branch.table + ` m
		          LEFT JOIN groups g ON g.id = NULLIF(m.group_id, 0) ` + where + `
		          GROUP BY m.platform, g.name, g.platform, m.group_id, m.model`
		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var platform, groupName, groupPlatform, model string
			var groupID, count int64
			if err := rows.Scan(&platform, &groupName, &groupPlatform, &groupID, &model, &count); err != nil {
				_ = rows.Close()
				return nil, err
			}
			platformCounts[platform] += count
			displayModel := channelMonitorV2DisplayModel(cfg, platform, model)
			modelKey := platform + "\x00" + displayModel
			currentModel := modelCounts[modelKey]
			currentModel.count += count
			if currentModel.platform == "" {
				currentModel.platform = platform
			}
			modelCounts[modelKey] = currentModel
			if groupID > 0 {
				current := groupCounts[groupID]
				current.name = groupName
				current.platform = groupPlatform
				current.count += count
				groupCounts[groupID] = current
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	result := &service.ChannelMonitorV2Dimensions{
		Platforms: []service.ChannelMonitorV2Dimension{},
		Groups:    []service.ChannelMonitorV2GroupDimension{},
		Models:    []service.ChannelMonitorV2Dimension{},
	}
	for value, count := range platformCounts {
		result.Platforms = append(result.Platforms, service.ChannelMonitorV2Dimension{Value: value, Label: value, RequestCount: count})
	}
	for value, meta := range modelCounts {
		result.Models = append(result.Models, service.ChannelMonitorV2Dimension{Value: value, Label: channelMonitorV2ModelLabel(value), Platform: meta.platform, RequestCount: meta.count})
	}
	for id, value := range groupCounts {
		result.Groups = append(result.Groups, service.ChannelMonitorV2GroupDimension{ID: id, Name: value.name, Platform: value.platform, RequestCount: value.count})
	}
	sort.Slice(result.Platforms, func(i, j int) bool { return result.Platforms[i].RequestCount > result.Platforms[j].RequestCount })
	sort.Slice(result.Models, func(i, j int) bool { return result.Models[i].RequestCount > result.Models[j].RequestCount })
	sort.Slice(result.Groups, func(i, j int) bool { return result.Groups[i].RequestCount > result.Groups[j].RequestCount })
	return result, nil
}

func (r *channelMonitorV2Repository) GetSnapshot(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, admin bool) (*service.ChannelMonitorV2Snapshot, error) {
	if channelMonitorV2RestrictedGroupScopeEmpty(filter, cfg) {
		return &service.ChannelMonitorV2Snapshot{Trend: []service.ChannelMonitorV2TrendPoint{}}, nil
	}
	coverage, err := r.loadCoverage(ctx, filter)
	if err != nil {
		return nil, err
	}
	effectiveFilter := channelMonitorV2CommonCoverageFilter(filter, *coverage)
	facts, err := r.loadFacts(ctx, effectiveFilter, cfg, coverage.DataThrough, true)
	if err != nil {
		return nil, err
	}
	histograms, err := r.loadHistograms(ctx, effectiveFilter, cfg, 0, coverage.DataThrough, true)
	if err != nil {
		return nil, err
	}
	byBucket := map[string]*metricAccumulator{}
	total := newMetricAccumulator()
	for _, fact := range facts {
		if !channelMonitorV2ModelSelected(filter, cfg, fact.Platform, fact.Model) {
			continue
		}
		bucket := fact.BucketStart
		acc := byBucket[bucket]
		if acc == nil {
			acc = newMetricAccumulator()
			byBucket[bucket] = acc
		}
		acc.addFact(fact)
		total.addFact(fact)
	}
	for _, hist := range histograms {
		if !channelMonitorV2ModelSelected(filter, cfg, hist.Platform, hist.Model) {
			continue
		}
		if acc := byBucket[hist.BucketStart]; acc != nil {
			acc.addHistogram(hist)
		}
		total.addHistogram(hist)
	}
	minutes := channelMonitorV2CoveredMinutes(filter, *coverage)
	// Category-level ignored errors adjust error_rate without dropping volume.
	ignoredByBucket, ignoredTotal, err := r.loadIgnoredErrorCounts(ctx, effectiveFilter, cfg, coverage.DataThrough)
	if err != nil {
		return nil, fmt.Errorf("load ignored error counts: %w", err)
	}
	metrics := total.metric(minutes, admin)
	applyIgnoredErrors(&metrics, ignoredTotal)
	if !admin {
		cfg.UpdatedBy = nil
	}
	result := &service.ChannelMonitorV2Snapshot{Config: cfg, Coverage: *coverage, Metrics: metrics, Health: service.ChannelMonitorV2HealthForWithThresholds(metrics, cfg.HealthThresholds), Trend: []service.ChannelMonitorV2TrendPoint{}}
	keys := make([]string, 0, len(byBucket))
	for key := range byBucket {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		bucket, _ := time.Parse(time.RFC3339Nano, key)
		m := byBucket[key].metric(filter.Bucket.Minutes(), admin)
		applyIgnoredErrors(&m, ignoredByBucket[key])
		result.Trend = append(result.Trend, service.ChannelMonitorV2TrendPoint{
			BucketStart: bucket,
			Metrics:     m,
			Health:      service.ChannelMonitorV2HealthForWithThresholds(m, cfg.HealthThresholds),
			DataStatus: service.ChannelMonitorV2BucketDataStatus(
				bucket, bucket.Add(filter.Bucket), coverage.CoverageStart, coverage.DataThrough, coverage.RetentionStart,
			),
		})
	}
	return result, nil
}

func (r *channelMonitorV2Repository) GetModels(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, admin bool) (*service.ChannelMonitorV2List[service.ChannelMonitorV2ModelRow], error) {
	if channelMonitorV2RestrictedGroupScopeEmpty(filter, cfg) {
		return &service.ChannelMonitorV2List[service.ChannelMonitorV2ModelRow]{Items: []service.ChannelMonitorV2ModelRow{}}, nil
	}
	coverage, err := r.loadCoverage(ctx, filter)
	if err != nil {
		return nil, err
	}
	effectiveFilter := channelMonitorV2CommonCoverageFilter(filter, *coverage)
	facts, err := r.loadFacts(ctx, effectiveFilter, cfg, coverage.DataThrough, false)
	if err != nil {
		return nil, err
	}
	hist, err := r.loadHistograms(ctx, effectiveFilter, cfg, 0, coverage.DataThrough, false)
	if err != nil {
		return nil, err
	}
	accs := map[string]*metricAccumulator{}
	for _, platform := range channelMonitorV2EnabledPlatforms(cfg) {
		if len(filter.Platforms) > 0 && !containsString(filter.Platforms, platform) {
			continue
		}
		models := configuredChannelMonitorV2Models(cfg, platform, filter)
		for _, model := range models {
			if model == "" {
				continue
			}
			key := platform + "\x00" + model
			if accs[key] == nil {
				accs[key] = newMetricAccumulator()
			}
		}
	}
	for _, fact := range facts {
		if !channelMonitorV2ModelSelected(filter, cfg, fact.Platform, fact.Model) {
			continue
		}
		model := channelMonitorV2DisplayModel(cfg, fact.Platform, fact.Model)
		key := fact.Platform + "\x00" + model
		if accs[key] == nil {
			accs[key] = newMetricAccumulator()
		}
		accs[key].addFact(fact)
	}
	for _, h := range hist {
		if !channelMonitorV2ModelSelected(filter, cfg, h.Platform, h.Model) {
			continue
		}
		key := h.Platform + "\x00" + channelMonitorV2DisplayModel(cfg, h.Platform, h.Model)
		if accs[key] != nil {
			accs[key].addHistogram(h)
		}
	}
	// Per platform+model ignored counts for error_rate adjustment.
	ignoredByPM, _, err := r.loadIgnoredErrorCountsByPlatformModel(ctx, effectiveFilter, cfg, coverage.DataThrough)
	if err != nil {
		return nil, fmt.Errorf("load ignored error counts by platform/model: %w", err)
	}
	items := make([]service.ChannelMonitorV2ModelRow, 0, len(accs))
	minutes := channelMonitorV2CoveredMinutes(filter, *coverage)
	for key, acc := range accs {
		parts := strings.SplitN(key, "\x00", 2)
		metrics := acc.metric(minutes, admin)
		applyIgnoredErrors(&metrics, ignoredByPM[key])
		items = append(items, service.ChannelMonitorV2ModelRow{Platform: parts[0], Model: parts[1], Metrics: metrics, Health: service.ChannelMonitorV2HealthForWithThresholds(metrics, cfg.HealthThresholds)})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Metrics.RequestCount > items[j].Metrics.RequestCount })
	return &service.ChannelMonitorV2List[service.ChannelMonitorV2ModelRow]{Coverage: *coverage, Items: items}, nil
}

type channelMonitorV2MatrixKey struct {
	platform, model string
	groupID         int64
}

type channelMonitorV2MatrixAccumulator struct {
	groupName string
	total     *metricAccumulator
	buckets   map[string]*metricAccumulator
}

func (r *channelMonitorV2Repository) GetMatrix(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, groupBy service.ChannelMonitorV2GroupBy, admin bool) (*service.ChannelMonitorV2Matrix, error) {
	if channelMonitorV2RestrictedGroupScopeEmpty(filter, cfg) {
		return &service.ChannelMonitorV2Matrix{GroupBy: groupBy, Items: []service.ChannelMonitorV2MatrixRow{}}, nil
	}
	coverage, err := r.loadCoverage(ctx, filter)
	if err != nil {
		return nil, err
	}
	effectiveFilter := channelMonitorV2CommonCoverageFilter(filter, *coverage)
	facts, err := r.loadFacts(ctx, effectiveFilter, cfg, coverage.DataThrough, true)
	if err != nil {
		return nil, err
	}
	histograms, err := r.loadHistograms(ctx, effectiveFilter, cfg, 0, coverage.DataThrough, true)
	if err != nil {
		return nil, err
	}

	seedGroupIDs := configuredChannelMonitorV2GroupIDs(filter, cfg)
	// Empty config group list means all groups — load active groups so matrix seed
	// can materialize real platform/group rows (not bare platform placeholders).
	if len(seedGroupIDs) == 0 && !filter.RestrictGroups &&
		(groupBy == service.ChannelMonitorV2GroupByPlatformGroup || groupBy == service.ChannelMonitorV2GroupByPlatformGroupModel) {
		allIDs, loadErr := r.listActiveGroupIDs(ctx)
		if loadErr != nil {
			return nil, loadErr
		}
		seedGroupIDs = allIDs
	}
	groupInfo, err := r.loadChannelMonitorV2GroupInfo(ctx, seedGroupIDs)
	if err != nil {
		return nil, err
	}
	accs := seedChannelMonitorV2MatrixAccumulators(filter, cfg, groupBy, groupInfo)
	for _, fact := range facts {
		if !channelMonitorV2ModelSelected(filter, cfg, fact.Platform, fact.Model) {
			continue
		}
		// platform_group dimensions require a real group; skip group_id=0 traffic rows.
		if (groupBy == service.ChannelMonitorV2GroupByPlatformGroup || groupBy == service.ChannelMonitorV2GroupByPlatformGroupModel) &&
			fact.GroupID <= 0 {
			continue
		}
		key := channelMonitorV2MatrixDimensionKey(groupBy, cfg, fact.Platform, fact.GroupID, fact.Model)
		acc := accs[key]
		if acc == nil {
			acc = &channelMonitorV2MatrixAccumulator{total: newMetricAccumulator(), buckets: make(map[string]*metricAccumulator)}
			accs[key] = acc
		}
		if key.groupID > 0 {
			acc.groupName = fact.GroupName
		}
		bucket := acc.buckets[fact.BucketStart]
		if bucket == nil {
			bucket = newMetricAccumulator()
			acc.buckets[fact.BucketStart] = bucket
		}
		acc.total.addFact(fact)
		bucket.addFact(fact)
	}
	for _, histogram := range histograms {
		if !channelMonitorV2ModelSelected(filter, cfg, histogram.Platform, histogram.Model) {
			continue
		}
		if (groupBy == service.ChannelMonitorV2GroupByPlatformGroup || groupBy == service.ChannelMonitorV2GroupByPlatformGroupModel) &&
			histogram.GroupID <= 0 {
			continue
		}
		key := channelMonitorV2MatrixDimensionKey(groupBy, cfg, histogram.Platform, histogram.GroupID, histogram.Model)
		acc := accs[key]
		if acc == nil {
			continue
		}
		acc.total.addHistogram(histogram)
		if bucket := acc.buckets[histogram.BucketStart]; bucket != nil {
			bucket.addHistogram(histogram)
		}
	}

	result := &service.ChannelMonitorV2Matrix{GroupBy: groupBy, Coverage: *coverage, Items: make([]service.ChannelMonitorV2MatrixRow, 0, len(accs))}
	minutes := channelMonitorV2CoveredMinutes(filter, *coverage)
	ignoredByDimBucket, ignoredByDim, err := r.loadIgnoredErrorCountsByMatrixKey(ctx, effectiveFilter, cfg, groupBy, coverage.DataThrough)
	if err != nil {
		return nil, fmt.Errorf("load ignored error counts by matrix key: %w", err)
	}
	for key, acc := range accs {
		// platform_group views only emit rows with a real group_id.
		if (groupBy == service.ChannelMonitorV2GroupByPlatformGroup || groupBy == service.ChannelMonitorV2GroupByPlatformGroupModel) &&
			key.groupID <= 0 {
			continue
		}
		metrics := acc.total.metric(minutes, admin)
		applyIgnoredErrors(&metrics, ignoredByDim[key])
		row := service.ChannelMonitorV2MatrixRow{Platform: key.platform, GroupName: acc.groupName, Model: key.model, Metrics: metrics, Health: service.ChannelMonitorV2HealthForWithThresholds(metrics, cfg.HealthThresholds), Buckets: []service.ChannelMonitorV2TrendPoint{}}
		if key.groupID > 0 {
			groupID := key.groupID
			row.GroupID = &groupID
		}
		bucketKeys := make([]string, 0, len(acc.buckets))
		for bucket := range acc.buckets {
			bucketKeys = append(bucketKeys, bucket)
		}
		sort.Strings(bucketKeys)
		// Availability: share of traffic-bearing buckets that were not critical.
		// Buckets without traffic stay out of the denominator — an idle channel
		// has unknown availability, not zero.
		availability := &channelMonitorV2AvailabilityAccumulator{}
		for _, bucketKey := range bucketKeys {
			bucketStart, parseErr := time.Parse(time.RFC3339Nano, bucketKey)
			if parseErr != nil {
				continue
			}
			bucketMetrics := acc.buckets[bucketKey].metric(filter.Bucket.Minutes(), admin)
			applyIgnoredErrors(&bucketMetrics, ignoredByDimBucket[key][bucketKey])
			bucketHealth := service.ChannelMonitorV2HealthForWithThresholds(bucketMetrics, cfg.HealthThresholds)
			availability.add(bucketMetrics.RequestCount, bucketHealth.Overall)
			row.Buckets = append(row.Buckets, service.ChannelMonitorV2TrendPoint{
				BucketStart: bucketStart,
				Metrics:     bucketMetrics,
				Health:      bucketHealth,
				DataStatus: service.ChannelMonitorV2BucketDataStatus(
					bucketStart, bucketStart.Add(filter.Bucket), coverage.CoverageStart, coverage.DataThrough, coverage.RetentionStart,
				),
			})
		}
		row.Metrics.AvailabilityRate = availability.rate()
		if key.groupID > 0 {
			if info, ok := groupInfo[key.groupID]; ok && info.rateMultiplier > 0 {
				multiplier := info.rateMultiplier
				row.GroupRateMultiplier = &multiplier
			}
		}
		result.Items = append(result.Items, row)
	}
	sort.Slice(result.Items, func(i, j int) bool {
		a, b := result.Items[i], result.Items[j]
		if a.Platform != b.Platform {
			return a.Platform < b.Platform
		}
		if a.GroupName != b.GroupName {
			return a.GroupName < b.GroupName
		}
		if a.GroupID != nil && b.GroupID != nil && *a.GroupID != *b.GroupID {
			return *a.GroupID < *b.GroupID
		}
		return a.Model < b.Model
	})
	return result, nil
}

func channelMonitorV2MatrixDimensionKey(groupBy service.ChannelMonitorV2GroupBy, cfg service.ChannelMonitorV2Config, platform string, groupID int64, model string) channelMonitorV2MatrixKey {
	key := channelMonitorV2MatrixKey{platform: platform}
	if groupBy == service.ChannelMonitorV2GroupByPlatformGroup || groupBy == service.ChannelMonitorV2GroupByPlatformGroupModel {
		key.groupID = groupID
	}
	if groupBy == service.ChannelMonitorV2GroupByPlatformModel || groupBy == service.ChannelMonitorV2GroupByPlatformGroupModel {
		key.model = channelMonitorV2DisplayModel(cfg, platform, model)
	}
	return key
}

func seedChannelMonitorV2MatrixAccumulators(filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, groupBy service.ChannelMonitorV2GroupBy, groupInfo map[int64]channelMonitorV2GroupInfo) map[channelMonitorV2MatrixKey]*channelMonitorV2MatrixAccumulator {
	accs := map[channelMonitorV2MatrixKey]*channelMonitorV2MatrixAccumulator{}
	platforms := channelMonitorV2EnabledPlatforms(cfg)
	if len(filter.Platforms) > 0 {
		platforms = intersectStrings(platforms, filter.Platforms)
	}
	// Platform-only groupBy seeds groupID=0. When group is part of the dimension
	// (platform_group / platform_group_model), never seed a bare platform row —
	// only real group IDs (from config or discovered groupInfo).
	needsGroup := groupBy == service.ChannelMonitorV2GroupByPlatformGroup || groupBy == service.ChannelMonitorV2GroupByPlatformGroupModel
	groupIDs := []int64{0}
	if needsGroup {
		groupIDs = configuredChannelMonitorV2GroupIDs(filter, cfg)
		if len(groupIDs) == 0 && !filter.RestrictGroups {
			// Empty config group list means "all groups": use discovered active groups.
			for id := range groupInfo {
				groupIDs = append(groupIDs, id)
			}
			sort.Slice(groupIDs, func(i, j int) bool { return groupIDs[i] < groupIDs[j] })
		}
		// Still empty → seed nothing; rows come only from fact traffic.
		if len(groupIDs) == 0 {
			return accs
		}
	}
	for _, platform := range platforms {
		models := []string{""}
		if groupBy == service.ChannelMonitorV2GroupByPlatformModel || groupBy == service.ChannelMonitorV2GroupByPlatformGroupModel {
			models = configuredChannelMonitorV2Models(cfg, platform, filter)
			if len(models) == 0 {
				models = []string{""}
			}
		}
		for _, groupID := range groupIDs {
			info := groupInfo[groupID]
			if needsGroup {
				if groupID <= 0 {
					continue
				}
				if info.platform == "" || info.platform != platform {
					continue
				}
			}
			for _, model := range models {
				key := channelMonitorV2MatrixKey{platform: platform}
				if needsGroup {
					key.groupID = groupID
				}
				if groupBy == service.ChannelMonitorV2GroupByPlatformModel || groupBy == service.ChannelMonitorV2GroupByPlatformGroupModel {
					key.model = model
				}
				if accs[key] == nil {
					accs[key] = &channelMonitorV2MatrixAccumulator{groupName: info.name, total: newMetricAccumulator(), buckets: make(map[string]*metricAccumulator)}
				}
			}
		}
	}
	return accs
}

func configuredChannelMonitorV2Models(cfg service.ChannelMonitorV2Config, platform string, filter service.ChannelMonitorV2Filter) []string {
	models := []string{}
	for _, p := range cfg.Platforms {
		if p.Platform != platform {
			continue
		}
		models = append(models, p.Models...)
		break
	}
	if len(filter.Models) > 0 {
		if len(models) == 0 {
			models = append(models, filter.Models...)
		} else {
			models = intersectStrings(models, filter.Models)
		}
	}
	return models
}

// channelMonitorV2CatalogFilter clears multi-select dimensions so catalog endpoints
// return the full configured option set for the time window. Metrics queries must
// keep using the original filter.
func channelMonitorV2CatalogFilter(filter service.ChannelMonitorV2Filter) service.ChannelMonitorV2Filter {
	catalog := filter
	catalog.Platforms = nil
	catalog.GroupIDs = nil
	catalog.Models = nil
	return catalog
}

func configuredChannelMonitorV2GroupIDs(filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config) []int64 {
	groups, empty := channelMonitorV2ScopedGroupIDs(filter, cfg)
	if empty {
		return []int64{}
	}
	return groups
}

func channelMonitorV2ScopedGroupIDs(filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config) ([]int64, bool) {
	groups := append([]int64(nil), cfg.GroupIDs...)
	if filter.RestrictGroups {
		if len(groups) > 0 {
			groups = intersectInt64(groups, filter.AllowedGroupIDs)
		} else {
			groups = append([]int64(nil), filter.AllowedGroupIDs...)
		}
		if len(groups) == 0 {
			return nil, true
		}
	}
	if len(filter.GroupIDs) > 0 {
		if len(groups) > 0 {
			groups = intersectInt64(groups, filter.GroupIDs)
		} else {
			groups = append([]int64(nil), filter.GroupIDs...)
		}
		if len(groups) == 0 {
			return nil, true
		}
	}
	return groups, false
}

func channelMonitorV2RestrictedGroupScopeEmpty(filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config) bool {
	if !filter.RestrictGroups {
		return false
	}
	_, empty := channelMonitorV2ScopedGroupIDs(filter, cfg)
	return empty
}

// channelMonitorV2AvailabilityAccumulator tracks the share of traffic-bearing
// buckets that were not critical. Buckets without traffic are excluded from the
// denominator: an idle channel has unknown availability, not zero availability.
type channelMonitorV2AvailabilityAccumulator struct {
	trafficBuckets int64
	healthyBuckets int64
}

// add records one bucket. overall is the bucket health band.
func (a *channelMonitorV2AvailabilityAccumulator) add(requestCount int64, overall string) {
	if requestCount <= 0 {
		return
	}
	a.trafficBuckets++
	if overall != service.ChannelMonitorV2HealthCritical {
		a.healthyBuckets++
	}
}

// rate returns the availability share, or nil when no bucket carried traffic.
func (a *channelMonitorV2AvailabilityAccumulator) rate() *float64 {
	if a == nil || a.trafficBuckets == 0 {
		return nil
	}
	value := float64(a.healthyBuckets) / float64(a.trafficBuckets)
	return &value
}

type channelMonitorV2GroupInfo struct {
	name     string
	platform string
	// rateMultiplier is the group's billing multiplier (groups.rate_multiplier).
	// The passive monitor surfaces it next to the group name so operators can
	// tell tiers apart at a glance (e.g. "Codex Pro x1.5").
	rateMultiplier float64
}

func (r *channelMonitorV2Repository) listActiveGroupIDs(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM groups WHERE deleted_at IS NULL AND status = 'active' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *channelMonitorV2Repository) loadChannelMonitorV2GroupInfo(ctx context.Context, groupIDs []int64) (map[int64]channelMonitorV2GroupInfo, error) {
	out := map[int64]channelMonitorV2GroupInfo{}
	if len(groupIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id, COALESCE(name, ''), lower(COALESCE(NULLIF(TRIM(platform), ''), 'unknown')), COALESCE(rate_multiplier, 1) FROM groups WHERE id = ANY($1) AND deleted_at IS NULL AND status = 'active'`, pq.Array(groupIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var name, platform string
		var rateMultiplier float64
		if err := rows.Scan(&id, &name, &platform, &rateMultiplier); err != nil {
			return nil, err
		}
		out[id] = channelMonitorV2GroupInfo{name: name, platform: platform, rateMultiplier: rateMultiplier}
	}
	return out, rows.Err()
}

func (r *channelMonitorV2Repository) GetErrors(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, includeAdmin bool) (*service.ChannelMonitorV2List[service.ChannelMonitorV2ErrorRow], error) {
	coverage, err := r.loadCoverage(ctx, filter)
	if err != nil {
		return nil, err
	}
	filter = channelMonitorV2CommonCoverageFilter(filter, *coverage)
	counts := map[string]int64{}
	var total int64
	ignoredSet := service.ChannelMonitorV2IgnoredCategorySet(cfg)
	for _, branch := range channelMonitorV2SourceBranches(filter, channelMonitorV2FamilyError, coverage.DataThrough) {
		where, args, _ := channelMonitorV2BranchWhere(filter, cfg, "e", branch, false)
		query := `SELECT e.platform,e.model,e.error_category,SUM(e.error_requests) FROM ` + branch.table + ` e ` + where + ` AND e.taxonomy_version = ` + fmt.Sprint(service.ChannelMonitorV2TaxonomyVersion) + ` GROUP BY e.platform,e.model,e.error_category`
		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var platform, model, category string
			var count int64
			if err := rows.Scan(&platform, &model, &category, &count); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if !channelMonitorV2ModelSelected(filter, cfg, platform, model) {
				continue
			}
			if category == "" {
				category = "other"
			}
			counts[category] += count
			total += count
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	items := make([]service.ChannelMonitorV2ErrorRow, 0, len(counts))
	// Upstream message samples are admin-only: skip the raw ops_error_logs scan
	// for user-facing callers (privacy + avoids multi-million-row online scans).
	var details map[string][]service.ChannelMonitorV2ErrorDetail
	if includeAdmin {
		loaded, detailErr := r.loadErrorDetails(ctx, filter, cfg)
		if detailErr != nil {
			return nil, detailErr
		}
		details = loaded
	}
	for category, count := range counts {
		rate := 0.0
		if total > 0 {
			rate = float64(count) / float64(total)
		}
		_, ignored := ignoredSet[category]
		row := service.ChannelMonitorV2ErrorRow{Category: category, Count: count, Rate: rate, Ignored: ignored}
		if includeAdmin {
			row.Details = details[category]
		}
		items = append(items, row)
	}
	// Stable: counted categories first (by count), then ignored (grey in UI).
	sort.Slice(items, func(i, j int) bool {
		if items[i].Ignored != items[j].Ignored {
			return !items[i].Ignored && items[j].Ignored
		}
		return items[i].Count > items[j].Count
	})
	return &service.ChannelMonitorV2List[service.ChannelMonitorV2ErrorRow]{Coverage: *coverage, Items: items}, nil
}

func (r *channelMonitorV2Repository) loadErrorDetails(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config) (map[string][]service.ChannelMonitorV2ErrorDetail, error) {
	conditions := []string{
		"current_error.created_at >= $1",
		"current_error.created_at < $2",
		"NOT current_error.is_count_tokens",
		"(COALESCE(current_error.status_code, 0) >= 400 OR current_error.error_type = 'cyber_policy')",
		`(NULLIF(current_error.request_id, '') IS NULL OR NOT EXISTS (
				SELECT 1 FROM ops_error_logs newer
				WHERE newer.request_id = current_error.request_id
				  AND NOT newer.is_count_tokens
				  AND (COALESCE(newer.status_code, 0) >= 400 OR newer.error_type = 'cyber_policy')
				  AND (newer.created_at, newer.id) > (current_error.created_at, current_error.id)
		))`,
	}
	args := []any{filter.Start, filter.End}
	platforms := channelMonitorV2EnabledPlatforms(cfg)
	if len(filter.Platforms) > 0 {
		platforms = intersectStrings(platforms, filter.Platforms)
	}
	if len(platforms) > 0 {
		args = append(args, pq.Array(platforms))
		conditions = append(conditions, fmt.Sprintf("lower(COALESCE(NULLIF(TRIM(current_error.platform), ''), 'unknown')) = ANY($%d)", len(args)))
	} else {
		conditions = append(conditions, "FALSE")
	}
	groups, groupScopeEmpty := channelMonitorV2ScopedGroupIDs(filter, cfg)
	if groupScopeEmpty {
		conditions = append(conditions, "FALSE")
	} else if len(groups) > 0 {
		args = append(args, pq.Array(groups))
		conditions = append(conditions, fmt.Sprintf("COALESCE(current_error.group_id, 0) = ANY($%d)", len(args)))
	}
	query := `SELECT
			lower(COALESCE(NULLIF(TRIM(current_error.platform), ''), 'unknown')) AS platform,
			COALESCE(current_error.group_id, 0) AS group_id,
			COALESCE(NULLIF(TRIM(current_error.requested_model), ''), NULLIF(TRIM(current_error.model), ''), 'unknown') AS model,
			COALESCE(current_error.error_type, '') AS error_type,
			COALESCE(current_error.error_owner, '') AS error_owner,
			COALESCE(current_error.error_source, '') AS error_source,
			COALESCE(current_error.status_code, 0) AS status_code,
			COALESCE(current_error.upstream_status_code, 0) AS upstream_status_code,
			LEFT(COALESCE(NULLIF(current_error.upstream_error_message, ''), NULLIF(current_error.error_message, ''), NULLIF(current_error.upstream_error_detail, ''), NULLIF(current_error.error_body, ''), current_error.error_type, ''), 600) AS message,
			COUNT(*) AS count
		FROM ops_error_logs current_error
		WHERE ` + strings.Join(conditions, " AND ") + `
		GROUP BY 1,2,3,4,5,6,7,8,9
		ORDER BY count DESC
		LIMIT 400`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]service.ChannelMonitorV2ErrorDetail{}
	for rows.Next() {
		var platform, model, errorType, owner, source, message string
		var groupID int64
		var statusCode, upstreamStatusCode int
		var count int64
		if err := rows.Scan(&platform, &groupID, &model, &errorType, &owner, &source, &statusCode, &upstreamStatusCode, &message, &count); err != nil {
			return nil, err
		}
		if !channelMonitorV2ModelSelected(filter, cfg, platform, model) {
			continue
		}
		category := service.ClassifyChannelMonitorV2Error(service.ChannelMonitorV2ErrorInput{
			ErrorType:          errorType,
			ErrorOwner:         owner,
			ErrorSource:        source,
			StatusCode:         statusCode,
			UpstreamStatusCode: upstreamStatusCode,
			Message:            message,
		})
		if len(out[category]) >= 5 {
			continue
		}
		out[category] = append(out[category], service.ChannelMonitorV2ErrorDetail{
			Platform:           platform,
			Model:              channelMonitorV2DisplayModel(cfg, platform, model),
			ErrorType:          errorType,
			StatusCode:         statusCode,
			UpstreamStatusCode: upstreamStatusCode,
			Message:            sanitizeChannelMonitorV2ErrorDetail(message),
			Count:              count,
		})
	}
	return out, rows.Err()
}

func sanitizeChannelMonitorV2ErrorDetail(message string) string {
	message = strings.Join(strings.Fields(message), " ")
	replacements := []string{"Bearer ", "bearer ", "sk-", "sk-proj-"}
	for _, marker := range replacements {
		if idx := strings.Index(message, marker); idx >= 0 {
			end := idx + len(marker)
			for end < len(message) && message[end] != ' ' && message[end] != ',' && message[end] != '"' {
				end++
			}
			message = message[:idx] + marker + "****" + message[end:]
		}
	}
	if len(message) > 240 {
		message = message[:240] + "…"
	}
	return message
}

func (r *channelMonitorV2Repository) GetUsers(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, admin bool) (*service.ChannelMonitorV2List[service.ChannelMonitorV2UserRow], error) {
	coverage, err := r.loadCoverage(ctx, filter)
	if err != nil {
		return nil, err
	}
	effectiveFilter := channelMonitorV2CommonCoverageFilter(filter, *coverage)
	filter = effectiveFilter
	type userMeta struct{ email, username string }
	meta := map[int64]userMeta{}
	accs := map[int64]*metricAccumulator{}
	for _, branch := range channelMonitorV2SourceBranches(filter, channelMonitorV2FamilyUser, coverage.DataThrough) {
		where, args, _ := channelMonitorV2BranchWhere(filter, cfg, "m", branch, false)
		query := `SELECT m.user_id,COALESCE(u.email,''),COALESCE(u.username,''),m.platform,m.model,
		SUM(m.success_requests),SUM(m.error_requests),SUM(m.input_tokens),SUM(m.output_tokens),SUM(m.cache_creation_tokens),SUM(m.cache_read_tokens),SUM(m.ttft_sum_ms),SUM(m.ttft_count),SUM(m.duration_sum_ms),SUM(m.duration_count)
		FROM ` + branch.table + ` m LEFT JOIN users u ON u.id=m.user_id ` + where + ` GROUP BY m.user_id,u.email,u.username,m.platform,m.model`
		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var uid int64
			var email, username string
			var f channelMonitorV2Fact
			if err := rows.Scan(&uid, &email, &username, &f.Platform, &f.Model, &f.Success, &f.Errors, &f.Input, &f.Output, &f.CacheCreation, &f.CacheRead, &f.TTFTSum, &f.TTFTCount, &f.DurationSum, &f.DurationCount); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if !channelMonitorV2ModelSelected(filter, cfg, f.Platform, f.Model) {
				continue
			}
			if accs[uid] == nil {
				accs[uid] = newMetricAccumulator()
			}
			accs[uid].addFact(f)
			meta[uid] = userMeta{email, username}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	histograms, err := r.loadHistograms(ctx, filter, cfg, -1, coverage.DataThrough, false)
	if err != nil {
		return nil, err
	}
	for _, histogram := range histograms {
		if !channelMonitorV2ModelSelected(filter, cfg, histogram.Platform, histogram.Model) {
			continue
		}
		if acc := accs[histogram.UserID]; acc != nil {
			acc.addHistogram(histogram)
		}
	}
	// Error category facts are not per-user. Approximate ignored-error impact by
	// applying the window-level ignored/error ratio to each user's error count so
	// user-rank rates stay consistent with overview scoring.
	_, ignoredTotal, err := r.loadIgnoredErrorCounts(ctx, effectiveFilter, cfg, coverage.DataThrough)
	if err != nil {
		return nil, fmt.Errorf("load ignored error counts for users: %w", err)
	}
	var windowErrors int64
	for _, acc := range accs {
		windowErrors += acc.errors
	}
	ignoreRatio := 0.0
	if windowErrors > 0 && ignoredTotal > 0 {
		ignoreRatio = float64(ignoredTotal) / float64(windowErrors)
		if ignoreRatio > 1 {
			ignoreRatio = 1
		}
	}

	items := make([]service.ChannelMonitorV2UserRow, 0, len(accs))
	minutes := channelMonitorV2CoveredMinutes(filter, *coverage)
	for uid, acc := range accs {
		id := uid
		m := meta[uid]
		label := m.username
		if label == "" {
			label = m.email
		}
		metrics := acc.metric(minutes, false)
		if ignoreRatio > 0 && metrics.ErrorRequests > 0 {
			approxIgnored := int64(float64(metrics.ErrorRequests)*ignoreRatio + 0.5)
			applyIgnoredErrors(&metrics, approxIgnored)
		}
		// Recompute health after rate adjustment.
		// (metric() does not attach health; callers that need it recompute.)
		items = append(items, service.ChannelMonitorV2UserRow{UserID: &id, Email: m.email, Username: m.username, DisplayLabel: label, CanDrilldown: admin, Metrics: metrics})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Metrics.RequestCount > items[j].Metrics.RequestCount })
	return &service.ChannelMonitorV2List[service.ChannelMonitorV2UserRow]{Coverage: *coverage, Items: items}, nil
}

// loadFacts merges completed rollup history with the 1m tail. Each branch is a
// disjoint half-open range, so the union cannot double count.
func (r *channelMonitorV2Repository) loadFacts(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, dataThrough time.Time, byBucket bool) ([]channelMonitorV2Fact, error) {
	branches := channelMonitorV2SourceBranches(filter, channelMonitorV2FamilyMetrics, dataThrough)
	all := make([]channelMonitorV2Fact, 0)
	for _, branch := range branches {
		facts, err := r.loadFactsBranch(ctx, filter, cfg, branch, byBucket)
		if err != nil {
			return nil, err
		}
		all = append(all, facts...)
	}
	if byBucket {
		return mergeChannelMonitorV2Facts(all), nil
	}
	return all, nil
}

func (r *channelMonitorV2Repository) loadFactsBranch(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, branch channelMonitorV2SourceBranch, byBucket bool) ([]channelMonitorV2Fact, error) {
	where, args, bucketExpr := channelMonitorV2BranchWhere(filter, cfg, "m", branch, byBucket)
	group := "m.platform,m.group_id,g.name,m.model"
	if byBucket {
		group = bucketExpr + "," + group
	}
	query := `SELECT ` + bucketExpr + `,m.platform,m.group_id,COALESCE(g.name,''),m.model,SUM(m.success_requests),SUM(m.error_requests),SUM(m.upstream_affected_requests),SUM(m.upstream_attempt_count),SUM(m.input_tokens),SUM(m.output_tokens),SUM(m.cache_creation_tokens),SUM(m.cache_read_tokens),SUM(m.ttft_sum_ms),SUM(m.ttft_count),SUM(m.duration_sum_ms),SUM(m.duration_count) FROM ` + branch.table + ` m LEFT JOIN groups g ON g.id=NULLIF(m.group_id,0) ` + where + ` GROUP BY ` + group
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	facts := []channelMonitorV2Fact{}
	for rows.Next() {
		var bucket time.Time
		var f channelMonitorV2Fact
		if err := rows.Scan(&bucket, &f.Platform, &f.GroupID, &f.GroupName, &f.Model, &f.Success, &f.Errors, &f.UpstreamAffected, &f.UpstreamAttempts, &f.Input, &f.Output, &f.CacheCreation, &f.CacheRead, &f.TTFTSum, &f.TTFTCount, &f.DurationSum, &f.DurationCount); err != nil {
			return nil, err
		}
		f.BucketStart = bucket.UTC().Format(time.RFC3339Nano)
		facts = append(facts, f)
	}
	return facts, rows.Err()
}

func mergeChannelMonitorV2Facts(facts []channelMonitorV2Fact) []channelMonitorV2Fact {
	if len(facts) < 2 {
		return facts
	}
	out := make([]channelMonitorV2Fact, 0, len(facts))
	index := make(map[string]int, len(facts))
	for _, f := range facts {
		key := fmt.Sprintf("%s\x00%s\x00%d\x00%s", f.BucketStart, f.Platform, f.GroupID, f.Model)
		if i, ok := index[key]; ok {
			out[i].Success += f.Success
			out[i].Errors += f.Errors
			out[i].UpstreamAffected += f.UpstreamAffected
			out[i].UpstreamAttempts += f.UpstreamAttempts
			out[i].Input += f.Input
			out[i].Output += f.Output
			out[i].CacheCreation += f.CacheCreation
			out[i].CacheRead += f.CacheRead
			out[i].TTFTSum += f.TTFTSum
			out[i].TTFTCount += f.TTFTCount
			out[i].DurationSum += f.DurationSum
			out[i].DurationCount += f.DurationCount
			if out[i].GroupName == "" {
				out[i].GroupName = f.GroupName
			}
			continue
		}
		index[key] = len(out)
		out = append(out, f)
	}
	return out
}

func (r *channelMonitorV2Repository) loadHistograms(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, userID int64, dataThrough time.Time, byBucket bool) ([]channelMonitorV2Histogram, error) {
	branches := channelMonitorV2SourceBranches(filter, channelMonitorV2FamilyHistogram, dataThrough)
	all := make([]channelMonitorV2Histogram, 0)
	for _, branch := range branches {
		histograms, err := r.loadHistogramsBranch(ctx, filter, cfg, userID, branch, byBucket)
		if err != nil {
			return nil, err
		}
		all = append(all, histograms...)
	}
	if byBucket {
		return mergeChannelMonitorV2Histograms(all), nil
	}
	return all, nil
}

func (r *channelMonitorV2Repository) loadHistogramsBranch(ctx context.Context, filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, userID int64, branch channelMonitorV2SourceBranch, byBucket bool) ([]channelMonitorV2Histogram, error) {
	where, args, bucketExpr := channelMonitorV2BranchWhere(filter, cfg, "h", branch, byBucket)
	if userID < 0 {
		where += " AND h.user_id > 0"
	} else {
		args = append(args, userID)
		where += fmt.Sprintf(" AND h.user_id = $%d", len(args))
	}
	group := "h.platform,h.group_id,h.model,h.user_id,h.metric,h.upper_bound_ms"
	if byBucket {
		group = bucketExpr + "," + group
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+bucketExpr+`,h.platform,h.group_id,h.model,h.user_id,h.metric,h.upper_bound_ms,SUM(h.sample_count) FROM `+branch.table+` h `+where+` GROUP BY `+group, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []channelMonitorV2Histogram{}
	for rows.Next() {
		var bucket time.Time
		var h channelMonitorV2Histogram
		if err := rows.Scan(&bucket, &h.Platform, &h.GroupID, &h.Model, &h.UserID, &h.Metric, &h.UpperBound, &h.Count); err != nil {
			return nil, err
		}
		h.BucketStart = bucket.UTC().Format(time.RFC3339Nano)
		out = append(out, h)
	}
	return out, rows.Err()
}

func mergeChannelMonitorV2Histograms(histograms []channelMonitorV2Histogram) []channelMonitorV2Histogram {
	if len(histograms) < 2 {
		return histograms
	}
	out := make([]channelMonitorV2Histogram, 0, len(histograms))
	index := make(map[string]int, len(histograms))
	for _, h := range histograms {
		key := fmt.Sprintf("%s\x00%s\x00%d\x00%s\x00%d\x00%s\x00%d", h.BucketStart, h.Platform, h.GroupID, h.Model, h.UserID, h.Metric, h.UpperBound)
		if i, ok := index[key]; ok {
			out[i].Count += h.Count
			continue
		}
		index[key] = len(out)
		out = append(out, h)
	}
	return out
}

func (r *channelMonitorV2Repository) GetAggregationWatermark(ctx context.Context) (*service.ChannelMonitorV2AggregationWatermark, error) {
	var usageStart, errorStart, dataThrough, computed, backfill sql.NullTime
	err := r.db.QueryRowContext(ctx, `
		SELECT usage_coverage_start, error_coverage_start, data_through, last_successful_at, backfill_cursor
		FROM channel_monitor_v2_watermarks WHERE id = 1`).Scan(&usageStart, &errorStart, &dataThrough, &computed, &backfill)
	if err == sql.ErrNoRows {
		return &service.ChannelMonitorV2AggregationWatermark{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := &service.ChannelMonitorV2AggregationWatermark{HasData: dataThrough.Valid}
	if usageStart.Valid {
		out.UsageCoverageStart = usageStart.Time.UTC()
	}
	if errorStart.Valid {
		out.ErrorCoverageStart = errorStart.Time.UTC()
	}
	if dataThrough.Valid {
		out.DataThrough = dataThrough.Time.UTC()
	}
	if computed.Valid {
		out.LastSuccessfulAt = computed.Time.UTC()
	}
	if backfill.Valid {
		out.BackfillCursor = backfill.Time.UTC()
	}
	return out, nil
}

func (r *channelMonitorV2Repository) loadCoverage(ctx context.Context, filter service.ChannelMonitorV2Filter) (*service.ChannelMonitorV2Coverage, error) {
	wm, err := r.GetAggregationWatermark(ctx)
	if err != nil {
		return nil, err
	}
	if wm == nil {
		wm = &service.ChannelMonitorV2AggregationWatermark{}
	}
	now := time.Now().UTC()
	bootstrap := service.ChannelMonitorV2BootstrapProgress(now, wm.BackfillCursor, wm.HasData)
	retentionStart := now.Truncate(time.Minute).Add(-channelMonitorV2RetentionMax)
	if !wm.HasData || wm.DataThrough.IsZero() || wm.LastSuccessfulAt.IsZero() {
		return &service.ChannelMonitorV2Coverage{
			RequestedStart:        filter.Start,
			RequestedEnd:          filter.End,
			CoverageStart:         filter.End,
			DataThrough:           filter.Start,
			ComputedAt:            time.Time{},
			AggregationLagSeconds: 0,
			CoverageComplete:      false,
			BucketSeconds:         int(filter.Bucket.Seconds()),
			RetentionStart:        retentionStart,
			Bootstrap:             bootstrap,
		}, nil
	}
	coverageStart := filter.Start
	if !wm.UsageCoverageStart.IsZero() && wm.UsageCoverageStart.After(coverageStart) {
		coverageStart = wm.UsageCoverageStart
	}
	if !wm.ErrorCoverageStart.IsZero() && wm.ErrorCoverageStart.After(coverageStart) {
		coverageStart = wm.ErrorCoverageStart
	}
	through := filter.End
	if !wm.DataThrough.IsZero() && wm.DataThrough.Before(through) {
		through = wm.DataThrough
	}
	computedAt := wm.LastSuccessfulAt
	lag := int64(0)
	if !through.IsZero() {
		lag = int64(time.Since(through).Seconds())
		if lag < 0 {
			lag = 0
		}
	}
	// Complete = history depth for this range is filled (backfill reached
	// filter.Start). Do not require data_through >= filter.End: ParseFilter
	// aligns End to the next whole bucket (often in the future), so a healthy
	// minute-level lag would otherwise always show "partial historical coverage".
	return &service.ChannelMonitorV2Coverage{
		RequestedStart:        filter.Start,
		RequestedEnd:          filter.End,
		CoverageStart:         coverageStart,
		DataThrough:           through,
		ComputedAt:            computedAt,
		AggregationLagSeconds: lag,
		CoverageComplete:      channelMonitorV2HistoryCoverageComplete(coverageStart, filter.Start),
		BucketSeconds:         int(filter.Bucket.Seconds()),
		RetentionStart:        retentionStart,
		Bootstrap:             bootstrap,
	}, nil
}

// channelMonitorV2HistoryCoverageComplete is true when aggregated history
// reaches the requested window start. Trailing freshness is reported via
// data_through / aggregation_lag_seconds, not coverage_complete.
func channelMonitorV2HistoryCoverageComplete(coverageStart, filterStart time.Time) bool {
	if coverageStart.IsZero() || filterStart.IsZero() {
		return false
	}
	return !coverageStart.After(filterStart)
}

// channelMonitorV2TableFamily identifies one of the four time-series table
// families served by the passive monitor. Each family has a 1m fact table and a
// fixed-rollup table (bucket_seconds 300/3600/43200/86400).
type channelMonitorV2TableFamily int

const (
	channelMonitorV2FamilyMetrics channelMonitorV2TableFamily = iota
	channelMonitorV2FamilyUser
	channelMonitorV2FamilyError
	channelMonitorV2FamilyHistogram
)

func channelMonitorV2TablePrefix(family channelMonitorV2TableFamily) string {
	switch family {
	case channelMonitorV2FamilyUser:
		return "channel_monitor_v2_user_metrics"
	case channelMonitorV2FamilyError:
		return "channel_monitor_v2_error_metrics"
	case channelMonitorV2FamilyHistogram:
		return "channel_monitor_v2_latency_histograms"
	default:
		return "channel_monitor_v2_metrics"
	}
}

func channelMonitorV2FamilyOneMinuteRetention(family channelMonitorV2TableFamily) time.Duration {
	switch family {
	case channelMonitorV2FamilyUser:
		return channelMonitorV2RetentionUser1m
	case channelMonitorV2FamilyError:
		return channelMonitorV2RetentionError1m
	case channelMonitorV2FamilyHistogram:
		return channelMonitorV2RetentionHistogram1m
	default:
		return channelMonitorV2RetentionMetrics1m
	}
}

// channelMonitorV2SourceBucketSeconds selects the stored granularity used to
// serve a display bucket. The 1m facts only live for a few days, so wider
// windows (7d/30d) must be merged from a coarser rollup tier whose retention
// covers the requested window. A tier is only usable when its stored
// granularity divides the display bucket (we can merge, never split).
func channelMonitorV2SourceBucketSeconds(filter service.ChannelMonitorV2Filter, family channelMonitorV2TableFamily) int {
	target := int(filter.Bucket.Seconds())
	if target <= 0 {
		return 0
	}
	// Exact rollup buckets are served straight from their tier.
	switch target {
	case 300, 3600, 43200, 86400:
		return target
	}
	window := filter.End.Sub(filter.Start)
	tiers := []struct {
		seconds   int
		retention time.Duration
	}{
		{60, channelMonitorV2FamilyOneMinuteRetention(family)},
		{300, channelMonitorV2RetentionRollup5m},
		{3600, channelMonitorV2RetentionRollup1h},
		{43200, channelMonitorV2RetentionRollup12h},
		{86400, channelMonitorV2RetentionRollup1d},
	}
	source := 60
	for _, tier := range tiers {
		if target%tier.seconds != 0 {
			continue
		}
		if window > tier.retention {
			continue
		}
		source = tier.seconds
	}
	return source
}

// channelMonitorV2TableForGranularity returns the physical table for a stored
// granularity. Granularities above one minute live in the fixed rollup table.
func channelMonitorV2TableForGranularity(family channelMonitorV2TableFamily, bucketSeconds int) string {
	prefix := channelMonitorV2TablePrefix(family)
	if bucketSeconds > 60 {
		return prefix + "_rollup"
	}
	return prefix + "_1m"
}

// channelMonitorV2SourceTable returns the physical table that stores the
// selected source granularity for a filter.
func channelMonitorV2SourceTable(filter service.ChannelMonitorV2Filter, family channelMonitorV2TableFamily) string {
	return channelMonitorV2TableForGranularity(family, channelMonitorV2SourceBucketSeconds(filter, family))
}

// channelMonitorV2SourceBranch is one disjoint source range for a query.
// bucketSeconds is 0 for the 1m fact table and the stored tier for rollups.
type channelMonitorV2SourceBranch struct {
	table         string
	bucketSeconds int
	start         time.Time
	end           time.Time
	// exact is true when the stored bucket equals the requested display bucket.
	exact bool
}

// channelMonitorV2SourceBranches splits [filter.Start, filter.End) into the
// completed rollup history and a finer-grained tail. The split point is the
// end of the last stored rollup bucket fully covered by the 1m aggregation
// watermark (dataThrough). Both ranges are half-open and disjoint, so merging
// them cannot double count or drop a boundary request.
func channelMonitorV2SourceBranches(filter service.ChannelMonitorV2Filter, family channelMonitorV2TableFamily, dataThrough time.Time) []channelMonitorV2SourceBranch {
	target := int(filter.Bucket.Seconds())
	if target <= 0 || !filter.End.After(filter.Start) {
		return nil
	}
	source := channelMonitorV2SourceBucketSeconds(filter, family)
	if source <= 60 {
		return []channelMonitorV2SourceBranch{{
			table: channelMonitorV2TableForGranularity(family, 60),
			start: filter.Start,
			end:   filter.End,
			exact: target == 60,
		}}
	}
	completeThrough := filter.Start
	if !dataThrough.IsZero() {
		completeThrough = dataThrough.UTC().Truncate(time.Duration(source) * time.Second)
	}
	if completeThrough.After(filter.End) {
		completeThrough = filter.End
	}
	if completeThrough.Before(filter.Start) {
		completeThrough = filter.Start
	}
	branches := make([]channelMonitorV2SourceBranch, 0, 2)
	if completeThrough.After(filter.Start) {
		branches = append(branches, channelMonitorV2SourceBranch{
			table:         channelMonitorV2TableForGranularity(family, source),
			bucketSeconds: source,
			start:         filter.Start,
			end:           completeThrough,
			exact:         target == source,
		})
	}
	if filter.End.After(completeThrough) {
		branches = append(branches, channelMonitorV2SourceBranch{
			table: channelMonitorV2TableForGranularity(family, 60),
			start: completeThrough,
			end:   filter.End,
			exact: target == 60,
		})
	}
	return branches
}

// channelMonitorV2BranchWhere builds the WHERE clause, args and bucket
// expression for one source branch. The returned args are ordered for the
// generated SQL: the date_bin interval (when bucketing) comes first, then the
// branch start/end, platform/group filters and the rollup tier.
func channelMonitorV2BranchWhere(filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, alias string, branch channelMonitorV2SourceBranch, byBucket bool) (string, []any, string) {
	branchFilter := filter
	branchFilter.Start = branch.start
	branchFilter.End = branch.end
	where, args := channelMonitorV2Where(branchFilter, cfg, alias)
	if branch.bucketSeconds > 60 {
		args = append(args, branch.bucketSeconds)
		where += fmt.Sprintf(" AND %s.bucket_seconds = $%d", alias, len(args))
	}
	bucketExpr := "MIN(" + alias + ".bucket_start)"
	if byBucket {
		if branch.exact {
			bucketExpr = alias + ".bucket_start"
		} else {
			args = append([]any{fmt.Sprintf("%d seconds", int(filter.Bucket.Seconds()))}, args...)
			where = shiftSQLPlaceholders(where, 1)
			bucketExpr = channelMonitorV2DateBinExpr(alias + ".bucket_start")
		}
	}
	return where, args, bucketExpr
}

func channelMonitorV2MetricsTable(filter service.ChannelMonitorV2Filter) string {
	return channelMonitorV2SourceTable(filter, channelMonitorV2FamilyMetrics)
}

func channelMonitorV2UserMetricsTable(filter service.ChannelMonitorV2Filter) string {
	return channelMonitorV2SourceTable(filter, channelMonitorV2FamilyUser)
}

func channelMonitorV2ErrorMetricsTable(filter service.ChannelMonitorV2Filter) string {
	return channelMonitorV2SourceTable(filter, channelMonitorV2FamilyError)
}

func channelMonitorV2HistogramTable(filter service.ChannelMonitorV2Filter) string {
	return channelMonitorV2SourceTable(filter, channelMonitorV2FamilyHistogram)
}

// channelMonitorV2WhereWithRollup builds the shared WHERE clause and appends
// the rollup tier filter when the selected source is a rollup table. The third
// return value is the stored granularity (60 for the 1m tables).
func channelMonitorV2WhereWithRollup(filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, alias string, family channelMonitorV2TableFamily) (string, []any, int) {
	where, args := channelMonitorV2Where(filter, cfg, alias)
	bucketSeconds := channelMonitorV2SourceBucketSeconds(filter, family)
	if bucketSeconds > 60 {
		args = append(args, bucketSeconds)
		where += fmt.Sprintf(" AND %s.bucket_seconds = $%d", alias, len(args))
	}
	return where, args, bucketSeconds
}

func channelMonitorV2Where(filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, alias string) (string, []any) {
	conditions := []string{alias + ".bucket_start >= $1", alias + ".bucket_start < $2"}
	args := []any{filter.Start, filter.End}
	platforms := channelMonitorV2EnabledPlatforms(cfg)
	if len(filter.Platforms) > 0 {
		platforms = intersectStrings(platforms, filter.Platforms)
	}
	if len(platforms) > 0 {
		args = append(args, pq.Array(platforms))
		conditions = append(conditions, fmt.Sprintf("%s.platform = ANY($%d)", alias, len(args)))
	} else {
		conditions = append(conditions, "FALSE")
	}
	groups, groupScopeEmpty := channelMonitorV2ScopedGroupIDs(filter, cfg)
	if groupScopeEmpty {
		conditions = append(conditions, "FALSE")
	} else if len(groups) > 0 {
		args = append(args, pq.Array(groups))
		conditions = append(conditions, fmt.Sprintf("%s.group_id = ANY($%d)", alias, len(args)))
	}
	return "WHERE " + strings.Join(conditions, " AND "), args
}

func channelMonitorV2EnabledPlatforms(cfg service.ChannelMonitorV2Config) []string {
	out := []string{}
	for _, p := range cfg.Platforms {
		if p.Enabled {
			out = append(out, p.Platform)
		}
	}
	return out
}

// channelMonitorV2DisplayModel maps a raw model name for presentation.
// Semantics (parallel to empty group_ids = all groups):
//   - platform not in config / disabled → keep raw model (still collected)
//   - models list empty → show the real model name (no collapsing)
//   - models list non-empty → selected keep identity; everything else → __other__
func channelMonitorV2DisplayModel(cfg service.ChannelMonitorV2Config, platform, model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return service.ChannelMonitorV2OtherModel
	}
	for _, p := range cfg.Platforms {
		if p.Platform != platform {
			continue
		}
		// Empty allow-list: surface every real model instead of dumping into __other__.
		// Operators opt into the named + __other__ split only by listing models.
		if len(p.Models) == 0 {
			return model
		}
		for _, selected := range p.Models {
			if selected == model {
				return model
			}
		}
		return service.ChannelMonitorV2OtherModel
	}
	// Platform not configured: still show the real model so traffic is visible.
	return model
}
func channelMonitorV2ModelSelected(filter service.ChannelMonitorV2Filter, cfg service.ChannelMonitorV2Config, platform, model string) bool {
	if len(filter.Models) == 0 {
		return true
	}
	display := channelMonitorV2DisplayModel(cfg, platform, model)
	for _, selected := range filter.Models {
		if selected == display {
			return true
		}
	}
	return false
}
func channelMonitorV2ModelLabel(model string) string {
	if model == service.ChannelMonitorV2OtherModel {
		return "Other models"
	}
	return model
}

func channelMonitorV2CoveredMinutes(filter service.ChannelMonitorV2Filter, coverage service.ChannelMonitorV2Coverage) float64 {
	start := filter.Start
	if coverage.CoverageStart.After(start) {
		start = coverage.CoverageStart
	}
	end := filter.End
	if !coverage.DataThrough.IsZero() && coverage.DataThrough.Before(end) {
		end = coverage.DataThrough
	}
	if !start.Before(end) {
		return 1
	}
	return end.Sub(start).Minutes()
}

// Usage and error sources can have different retention windows. Composite
// health metrics must use their common interval; otherwise error rates mix
// unlike periods and RPM/TPM use a denominator shorter than their numerator.
func channelMonitorV2CommonCoverageFilter(filter service.ChannelMonitorV2Filter, coverage service.ChannelMonitorV2Coverage) service.ChannelMonitorV2Filter {
	if coverage.CoverageStart.After(filter.Start) {
		filter.Start = coverage.CoverageStart
	}
	// Do not clamp End to DataThrough. The source plan splits at DataThrough:
	// completed rollup history plus a 1m tail up to the requested End. Clamping
	// End would drop the tail branch and undercount the current bucket. The 1m
	// table has no rows beyond DataThrough, and the API marks those buckets
	// pending instead of fabricating zeros.
	return filter
}
func intersectStrings(a, b []string) []string {
	set := map[string]struct{}{}
	for _, v := range b {
		set[v] = struct{}{}
	}
	out := []string{}
	for _, v := range a {
		if _, ok := set[v]; ok {
			out = append(out, v)
		}
	}
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func intersectInt64(a, b []int64) []int64 {
	set := map[int64]struct{}{}
	for _, v := range b {
		set[v] = struct{}{}
	}
	out := []int64{}
	for _, v := range a {
		if _, ok := set[v]; ok {
			out = append(out, v)
		}
	}
	return out
}

// shiftSQLPlaceholders shifts existing positional placeholders by offset.
func shiftSQLPlaceholders(query string, offset int) string {
	for i := 64; i >= 1; i-- {
		query = strings.ReplaceAll(query, fmt.Sprintf("$%d", i), fmt.Sprintf("$%d", i+offset))
	}
	return query
}

type metricAccumulator struct {
	success, errors, upstreamAffected, upstreamAttempts, input, output, cacheCreation, cacheRead, ttftSum, ttftCount, durationSum, durationCount int64
	hist                                                                                                                                         map[string]map[int64]int64
}

func newMetricAccumulator() *metricAccumulator {
	return &metricAccumulator{hist: map[string]map[int64]int64{"ttft": {}, "duration": {}}}
}
func (a *metricAccumulator) addFact(f channelMonitorV2Fact) {
	a.success += f.Success
	a.errors += f.Errors
	a.upstreamAffected += f.UpstreamAffected
	a.upstreamAttempts += f.UpstreamAttempts
	a.input += f.Input
	a.output += f.Output
	a.cacheCreation += f.CacheCreation
	a.cacheRead += f.CacheRead
	a.ttftSum += f.TTFTSum
	a.ttftCount += f.TTFTCount
	a.durationSum += f.DurationSum
	a.durationCount += f.DurationCount
}
func (a *metricAccumulator) addHistogram(h channelMonitorV2Histogram) {
	if a.hist[h.Metric] == nil {
		a.hist[h.Metric] = map[int64]int64{}
	}
	a.hist[h.Metric][h.UpperBound] += h.Count
}
func (a *metricAccumulator) metric(minutes float64, admin bool) service.ChannelMonitorV2Metric {
	requests := a.success + a.errors
	tokens := a.input + a.output + a.cacheCreation + a.cacheRead
	denom := a.input + a.cacheCreation + a.cacheRead
	if minutes <= 0 {
		minutes = 1
	}
	m := service.ChannelMonitorV2Metric{SuccessRequests: a.success, ErrorRequests: a.errors, RequestCount: requests, HasTraffic: requests > 0, InputTokens: a.input, OutputTokens: a.output, CacheCreationTokens: a.cacheCreation, CacheReadTokens: a.cacheRead, TokenCount: tokens, RPM: float64(requests) / minutes, TPM: float64(tokens) / minutes, CacheRateNumerator: a.cacheRead, CacheRateDenominator: denom, TTFT: latencyMetric(a.ttftSum, a.ttftCount, a.hist["ttft"]), Duration: latencyMetric(a.durationSum, a.durationCount, a.hist["duration"])}
	if requests > 0 {
		m.ErrorRate = float64(a.errors) / float64(requests)
		m.SuccessRate = float64(a.success) / float64(requests)
	}
	if denom > 0 {
		m.CacheRate = float64(a.cacheRead) / float64(denom)
	}
	if admin {
		affected, attempts := a.upstreamAffected, a.upstreamAttempts
		m.UpstreamAffectedRequests = &affected
		m.UpstreamAttemptCount = &attempts
	}
	return m
}
func latencyMetric(sum, count int64, hist map[int64]int64) service.ChannelMonitorV2Latency {
	result := service.ChannelMonitorV2Latency{SampleCount: count}
	if count > 0 {
		avg := float64(sum) / float64(count)
		result.AvgMs = &avg
	}
	result.P50Ms = histPercentile(hist, 0.50)
	result.P90Ms = histPercentile(hist, 0.90)
	result.P95Ms = histPercentile(hist, 0.95)
	return result
}
func histPercentile(hist map[int64]int64, p float64) *int64 {
	var total int64
	keys := make([]int64, 0, len(hist))
	for bound, count := range hist {
		keys = append(keys, bound)
		total += count
	}
	if total == 0 {
		return nil
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	target := int64(float64(total)*p + 0.999999)
	var cumulative int64
	for _, bound := range keys {
		cumulative += hist[bound]
		if cumulative >= target {
			v := bound
			return &v
		}
	}
	v := keys[len(keys)-1]
	return &v
}

// applyIgnoredErrors rewrites ErrorRate so ignored categories do not inflate the
// scored error rate used by health. Absolute ErrorRequests / RequestCount stay
// for volume/RPM. SuccessRate remains true success/request (ignored errors are
// not treated as successes).
func applyIgnoredErrors(m *service.ChannelMonitorV2Metric, ignoredCount int64) {
	if m == nil || ignoredCount <= 0 || m.RequestCount <= 0 {
		return
	}
	if ignoredCount > m.ErrorRequests {
		ignoredCount = m.ErrorRequests
	}
	countedErrors := m.ErrorRequests - ignoredCount
	if countedErrors < 0 {
		countedErrors = 0
	}
	m.ErrorRate = float64(countedErrors) / float64(m.RequestCount)
	// Keep SuccessRate = SuccessRequests / RequestCount when absolute success is
	// known; fall back to residual only if SuccessRequests was never populated.
	if m.SuccessRequests > 0 || m.ErrorRequests >= m.RequestCount {
		m.SuccessRate = float64(m.SuccessRequests) / float64(m.RequestCount)
	}
	if m.SuccessRate < 0 {
		m.SuccessRate = 0
	}
	if m.SuccessRate > 1 {
		m.SuccessRate = 1
	}
}

// loadIgnoredErrorCounts returns per-bucket and total ignored error request counts
// for categories listed in cfg.IgnoredErrorCategories. Buckets use the same
// source branches and date_bin alignment as loadFacts.
func (r *channelMonitorV2Repository) loadIgnoredErrorCounts(
	ctx context.Context,
	filter service.ChannelMonitorV2Filter,
	cfg service.ChannelMonitorV2Config,
	dataThrough time.Time,
) (byBucket map[string]int64, total int64, err error) {
	byBucket = map[string]int64{}
	if len(cfg.IgnoredErrorCategories) == 0 {
		return byBucket, 0, nil
	}
	byBucketFlag := filter.Bucket > 0
	run := func(branch channelMonitorV2SourceBranch) (map[string]int64, int64, error) {
		where, args, bucketExpr := channelMonitorV2BranchWhere(filter, cfg, "e", branch, byBucketFlag)
		if !byBucketFlag {
			bucketExpr = "e.bucket_start"
		}
		groupBy := bucketExpr + ", e.platform, e.model"
		args = append(args, pq.Array(cfg.IgnoredErrorCategories), service.ChannelMonitorV2TaxonomyVersion)
		catIdx := len(args) - 1
		taxIdx := len(args)
		query := fmt.Sprintf(
			`SELECT %s, e.platform, e.model, SUM(e.error_requests)
			 FROM `+branch.table+` e %s
			 AND e.error_category = ANY($%d) AND e.taxonomy_version = $%d
			 GROUP BY %s`,
			bucketExpr, where, catIdx, taxIdx, groupBy,
		)
		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, 0, err
		}
		defer func() { _ = rows.Close() }()
		out := map[string]int64{}
		var sum int64
		for rows.Next() {
			var bucket time.Time
			var platform, model string
			var count int64
			if err := rows.Scan(&bucket, &platform, &model, &count); err != nil {
				return nil, 0, err
			}
			if !channelMonitorV2ModelSelected(filter, cfg, platform, model) {
				continue
			}
			key := bucket.UTC().Format(time.RFC3339Nano)
			out[key] += count
			sum += count
		}
		return out, sum, rows.Err()
	}
	for _, branch := range channelMonitorV2SourceBranches(filter, channelMonitorV2FamilyError, dataThrough) {
		part, sum, runErr := run(branch)
		if runErr != nil {
			return byBucket, total, runErr
		}
		for key, count := range part {
			byBucket[key] += count
		}
		total += sum
	}
	return byBucket, total, nil
}

// loadIgnoredErrorCountsByPlatformModel keys are platform + "\x00" + display model.
func (r *channelMonitorV2Repository) loadIgnoredErrorCountsByPlatformModel(
	ctx context.Context,
	filter service.ChannelMonitorV2Filter,
	cfg service.ChannelMonitorV2Config,
	dataThrough time.Time,
) (byPM map[string]int64, total int64, err error) {
	byPM = map[string]int64{}
	if len(cfg.IgnoredErrorCategories) == 0 {
		return byPM, 0, nil
	}
	run := func(branch channelMonitorV2SourceBranch) (map[string]int64, int64, error) {
		where, args, _ := channelMonitorV2BranchWhere(filter, cfg, "e", branch, false)
		args = append(args, pq.Array(cfg.IgnoredErrorCategories), service.ChannelMonitorV2TaxonomyVersion)
		catIdx := len(args) - 1
		taxIdx := len(args)
		query := fmt.Sprintf(
			`SELECT e.platform, e.model, SUM(e.error_requests)
			 FROM `+branch.table+` e %s
			 AND e.error_category = ANY($%d) AND e.taxonomy_version = $%d
			 GROUP BY e.platform, e.model`,
			where, catIdx, taxIdx,
		)
		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, 0, err
		}
		defer func() { _ = rows.Close() }()
		out := map[string]int64{}
		var sum int64
		for rows.Next() {
			var platform, model string
			var count int64
			if err := rows.Scan(&platform, &model, &count); err != nil {
				return nil, 0, err
			}
			if !channelMonitorV2ModelSelected(filter, cfg, platform, model) {
				continue
			}
			display := channelMonitorV2DisplayModel(cfg, platform, model)
			out[platform+"\x00"+display] += count
			sum += count
		}
		return out, sum, rows.Err()
	}
	for _, branch := range channelMonitorV2SourceBranches(filter, channelMonitorV2FamilyError, dataThrough) {
		part, sum, runErr := run(branch)
		if runErr != nil {
			return byPM, total, runErr
		}
		for key, count := range part {
			byPM[key] += count
		}
		total += sum
	}
	return byPM, total, nil
}

// loadIgnoredErrorCountsByMatrixKey returns ignored counts keyed by matrix dimension
// and by (dimension, bucket). Uses the same source branches as GetMatrix facts.
func (r *channelMonitorV2Repository) loadIgnoredErrorCountsByMatrixKey(
	ctx context.Context,
	filter service.ChannelMonitorV2Filter,
	cfg service.ChannelMonitorV2Config,
	groupBy service.ChannelMonitorV2GroupBy,
	dataThrough time.Time,
) (byDimBucket map[channelMonitorV2MatrixKey]map[string]int64, byDim map[channelMonitorV2MatrixKey]int64, err error) {
	byDimBucket = map[channelMonitorV2MatrixKey]map[string]int64{}
	byDim = map[channelMonitorV2MatrixKey]int64{}
	if len(cfg.IgnoredErrorCategories) == 0 {
		return byDimBucket, byDim, nil
	}
	byBucketFlag := filter.Bucket > 0
	run := func(branch channelMonitorV2SourceBranch) (map[channelMonitorV2MatrixKey]map[string]int64, map[channelMonitorV2MatrixKey]int64, error) {
		where, args, bucketExpr := channelMonitorV2BranchWhere(filter, cfg, "e", branch, byBucketFlag)
		if !byBucketFlag {
			bucketExpr = "e.bucket_start"
		}
		groupSQL := bucketExpr + ", e.platform, e.group_id, e.model"
		args = append(args, pq.Array(cfg.IgnoredErrorCategories), service.ChannelMonitorV2TaxonomyVersion)
		catIdx := len(args) - 1
		taxIdx := len(args)
		query := fmt.Sprintf(
			`SELECT %s, e.platform, e.group_id, e.model, SUM(e.error_requests)
			 FROM `+branch.table+` e %s
			 AND e.error_category = ANY($%d) AND e.taxonomy_version = $%d
			 GROUP BY %s`,
			bucketExpr, where, catIdx, taxIdx, groupSQL,
		)
		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = rows.Close() }()
		partBuckets := map[channelMonitorV2MatrixKey]map[string]int64{}
		partDim := map[channelMonitorV2MatrixKey]int64{}
		for rows.Next() {
			var bucket time.Time
			var platform, model string
			var groupID, count int64
			if err := rows.Scan(&bucket, &platform, &groupID, &model, &count); err != nil {
				return nil, nil, err
			}
			if !channelMonitorV2ModelSelected(filter, cfg, platform, model) {
				continue
			}
			bucketKey := bucket.UTC().Format(time.RFC3339Nano)
			key := channelMonitorV2MatrixDimensionKey(groupBy, cfg, platform, groupID, model)
			partDim[key] += count
			if partBuckets[key] == nil {
				partBuckets[key] = map[string]int64{}
			}
			partBuckets[key][bucketKey] += count
		}
		return partBuckets, partDim, rows.Err()
	}
	for _, branch := range channelMonitorV2SourceBranches(filter, channelMonitorV2FamilyError, dataThrough) {
		partBuckets, partDim, runErr := run(branch)
		if runErr != nil {
			return byDimBucket, byDim, runErr
		}
		for key, count := range partDim {
			byDim[key] += count
		}
		for key, buckets := range partBuckets {
			if byDimBucket[key] == nil {
				byDimBucket[key] = map[string]int64{}
			}
			for bucketKey, count := range buckets {
				byDimBucket[key][bucketKey] += count
			}
		}
	}
	return byDimBucket, byDim, nil
}
