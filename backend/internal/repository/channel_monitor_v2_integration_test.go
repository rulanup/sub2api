//go:build integration

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestChannelMonitorV2IntegrationTailFill verifies the completed-rollup + 1m
// tail query against raw usage_logs/ops_error_logs. It is opt-in because it
// writes test-owned rows to a real database and temporarily adjusts the
// aggregation watermark. Run with:
//
//	SUB2API_INTEGRATION_DSN='postgres://...' go test -tags integration ./internal/repository -run TestChannelMonitorV2IntegrationTailFill
//
// The test only deletes rows whose request_id starts with its own prefix and
// the test group it creates. It restores the watermark snapshot afterwards.
func TestChannelMonitorV2IntegrationTailFill(t *testing.T) {
	dsn := os.Getenv("SUB2API_INTEGRATION_DSN")
	if dsn == "" {
		t.Skip("SUB2API_INTEGRATION_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	ctx := context.Background()

	var userID, apiKeyID, accountID int64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT id FROM users ORDER BY id LIMIT 1").Scan(&userID))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT id FROM api_keys ORDER BY id LIMIT 1").Scan(&apiKeyID))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT id FROM accounts ORDER BY id LIMIT 1").Scan(&accountID))

	now := time.Now().UTC().Truncate(time.Minute)
	run := fmt.Sprintf("%d", time.Now().UnixNano())
	prefix := "it-monitor-" + run
	var groupID int64
	require.NoError(t, db.QueryRowContext(ctx, `
		INSERT INTO groups (name, platform, rate_multiplier, status, is_exclusive, is_private)
		VALUES ($1, 'openai', 1.0, 'active', false, false) RETURNING id`, prefix).Scan(&groupID))

	snap, hasSnap, err := readWatermarkSnapshot(ctx, db)
	require.NoError(t, err)

	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, "DELETE FROM usage_logs WHERE request_id LIKE $1", prefix+"%")
		_, _ = db.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE request_id LIKE $1", prefix+"%")
		for _, table := range []string{
			"channel_monitor_v2_metrics_rollup",
			"channel_monitor_v2_user_metrics_rollup",
			"channel_monitor_v2_error_metrics_rollup",
			"channel_monitor_v2_latency_histograms_rollup",
			"channel_monitor_v2_metrics_1m",
			"channel_monitor_v2_user_metrics_1m",
			"channel_monitor_v2_error_metrics_1m",
			"channel_monitor_v2_latency_histograms_1m",
		} {
			_, _ = db.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE group_id = $1", table), groupID)
		}
		_, _ = db.ExecContext(ctx, "DELETE FROM groups WHERE id = $1", groupID)
		restoreWatermarkSnapshot(ctx, db, snap, hasSnap)
		_ = db.Close()
	})

	// Seed eight 15m buckets. Bucket 6 straddles the split point used below;
	// bucket 8 is intentionally left empty (latest bucket with no traffic).
	baseStart := now.Add(-2 * time.Hour).Truncate(15 * time.Minute)
	filter24Start := baseStart
	filter24End := baseStart.Add(9 * 15 * time.Minute)
	type slot struct {
		bucket int
		offset time.Duration
		ok     int
		errs   int
	}
	slots := []slot{
		{bucket: 0, offset: time.Minute, ok: 60},
		{bucket: 1, offset: time.Minute, ok: 50, errs: 6},
		{bucket: 2, offset: time.Minute, ok: 100, errs: 50},
		{bucket: 3, offset: time.Minute, ok: 49},
		{bucket: 4, offset: time.Minute, ok: 1},
		{bucket: 5, offset: time.Minute, errs: 1},
		{bucket: 6, offset: time.Minute, ok: 30},
		{bucket: 6, offset: 7 * time.Minute, ok: 40},
		{bucket: 7, offset: time.Minute, ok: 50},
	}
	for i, s := range slots {
		ts := baseStart.Add(time.Duration(s.bucket)*15*time.Minute + s.offset)
		seedUsageSlot(t, ctx, db, userID, apiKeyID, accountID, groupID, prefix, fmt.Sprintf("%d", i), ts, s.ok, s.errs)
	}
	// Boundary requests: exactly on the 15m boundary and one microsecond before.
	boundary := baseStart.Add(7 * 15 * time.Minute)
	seedUsageSlot(t, ctx, db, userID, apiKeyID, accountID, groupID, prefix, "boundary-at", boundary, 1, 0)
	seedUsageSlot(t, ctx, db, userID, apiKeyID, accountID, groupID, prefix, "boundary-before", boundary.Add(-time.Microsecond), 1, 0)

	// Generate 1m facts and rollups for the seeded window.
	repo := NewChannelMonitorV2Repository(db)
	require.NoError(t, repo.RecomputeRange(ctx, now.Add(-3*time.Hour), now.Add(time.Minute)))

	cfg := service.ChannelMonitorV2Config{
		Enabled:   true,
		Platforms: []service.ChannelMonitorV2PlatformConfig{{Platform: "openai", Enabled: true}},
		GroupIDs:  []int64{groupID},
	}
	// Default thresholds are enough; make the cache target explicit.
	cfg.HealthThresholds = service.DefaultChannelMonitorV2HealthThresholds()

	// 1) 90m: source is 1m, watermark is current, all returned buckets complete.
	filter90 := service.ChannelMonitorV2Filter{
		Range: "90m", GroupIDs: []int64{groupID},
		Start:  now.Add(-90 * time.Minute).Truncate(time.Minute),
		End:    now.Truncate(time.Minute).Add(time.Minute),
		Bucket: time.Minute,
	}
	matrix90, err := repo.GetMatrix(ctx, filter90, cfg, service.ChannelMonitorV2GroupByPlatformGroup, true)
	require.NoError(t, err)
	compareMatrixToRaw(t, ctx, db, matrix90, filter90, groupID, prefix, time.Minute)

	// 2) Simulate a lagging rollup: set data_through inside bucket 6 and remove
	// the tail rollup rows. The API must still return the full raw totals.
	split := baseStart.Add(6*15*time.Minute + 5*time.Minute)
	_, err = db.ExecContext(ctx, "UPDATE channel_monitor_v2_watermarks SET data_through = $1 WHERE id = 1", split)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		DELETE FROM channel_monitor_v2_metrics_rollup
		WHERE group_id = $1 AND bucket_seconds = 300 AND bucket_start >= $2`, groupID, split)
	require.NoError(t, err)
	hourStart := split.Truncate(time.Hour)
	_, err = db.ExecContext(ctx, `
		DELETE FROM channel_monitor_v2_metrics_rollup
		WHERE group_id = $1 AND bucket_seconds = 3600 AND bucket_start >= $2`, groupID, hourStart)
	require.NoError(t, err)

	filter24 := service.ChannelMonitorV2Filter{
		Range: "24h", GroupIDs: []int64{groupID},
		Start: filter24Start, End: filter24End, Bucket: 15 * time.Minute,
	}
	var tail1mRows, tailRollupRows int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM channel_monitor_v2_metrics_1m WHERE group_id=$1 AND bucket_start >= $2 AND bucket_start < $3`, groupID, split, filter24End).Scan(&tail1mRows))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM channel_monitor_v2_metrics_rollup WHERE group_id=$1 AND bucket_seconds=300 AND bucket_start >= $2 AND bucket_start < $3`, groupID, split, filter24End).Scan(&tailRollupRows))
	require.Zero(t, tailRollupRows, "tail 5m rollup rows were removed to simulate lag")
	require.Greater(t, tail1mRows, 0, "1m tail facts must exist")
	matrix24, err := repo.GetMatrix(ctx, filter24, cfg, service.ChannelMonitorV2GroupByPlatformGroup, true)
	require.NoError(t, err)
	compareMatrixToRaw(t, ctx, db, matrix24, filter24, groupID, prefix, 15*time.Minute)

	// 3) 7d / 30d: source is 1h rollup, tail is 1m. The current hour rollup is
	// removed above, so the target 2h/8h bucket must merge rollup + 1m tail.
	filter7 := service.ChannelMonitorV2Filter{
		Range: "7d", GroupIDs: []int64{groupID},
		Start:  now.Add(-7 * 24 * time.Hour).Truncate(2 * time.Hour),
		End:    now.Truncate(2 * time.Hour).Add(2 * time.Hour),
		Bucket: 2 * time.Hour,
	}
	matrix7, err := repo.GetMatrix(ctx, filter7, cfg, service.ChannelMonitorV2GroupByPlatformGroup, true)
	require.NoError(t, err)
	compareMatrixToRaw(t, ctx, db, matrix7, filter7, groupID, prefix, 2*time.Hour)

	filter30 := service.ChannelMonitorV2Filter{
		Range: "30d", GroupIDs: []int64{groupID},
		Start:  now.Add(-30 * 24 * time.Hour).Truncate(8 * time.Hour),
		End:    now.Truncate(8 * time.Hour).Add(8 * time.Hour),
		Bucket: 8 * time.Hour,
	}
	matrix30, err := repo.GetMatrix(ctx, filter30, cfg, service.ChannelMonitorV2GroupByPlatformGroup, true)
	require.NoError(t, err)
	compareMatrixToRaw(t, ctx, db, matrix30, filter30, groupID, prefix, 8*time.Hour)

	// 4) Historical backfill incomplete: coverage starts inside the 24h window.
	_, err = db.ExecContext(ctx, "UPDATE channel_monitor_v2_watermarks SET usage_coverage_start = $1, error_coverage_start = $1 WHERE id = 1", now.Add(-45*time.Minute))
	require.NoError(t, err)
	matrixPartial, err := repo.GetMatrix(ctx, filter24, cfg, service.ChannelMonitorV2GroupByPlatformGroup, true)
	require.NoError(t, err)
	require.False(t, matrixPartial.Coverage.CoverageComplete)
	require.WithinDuration(t, now.Add(-45*time.Minute), matrixPartial.Coverage.CoverageStart, time.Second)
}

type watermarkSnapshot struct {
	usageStart, errorStart, dataThrough, computed, backfill sql.NullTime
}

func readWatermarkSnapshot(ctx context.Context, db *sql.DB) (watermarkSnapshot, bool, error) {
	var s watermarkSnapshot
	err := db.QueryRowContext(ctx, `
		SELECT usage_coverage_start, error_coverage_start, data_through, last_successful_at, backfill_cursor
		FROM channel_monitor_v2_watermarks WHERE id = 1`).
		Scan(&s.usageStart, &s.errorStart, &s.dataThrough, &s.computed, &s.backfill)
	if err == sql.ErrNoRows {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	return s, true, nil
}

func restoreWatermarkSnapshot(ctx context.Context, db *sql.DB, s watermarkSnapshot, exists bool) {
	if !exists {
		_, _ = db.ExecContext(ctx, "DELETE FROM channel_monitor_v2_watermarks WHERE id = 1")
		return
	}
	_, _ = db.ExecContext(ctx, `
		UPDATE channel_monitor_v2_watermarks
		SET usage_coverage_start = $1, error_coverage_start = $2, data_through = $3,
		    last_successful_at = $4, backfill_cursor = $5
		WHERE id = 1`, s.usageStart, s.errorStart, s.dataThrough, s.computed, s.backfill)
}

func seedUsageSlot(t *testing.T, ctx context.Context, db *sql.DB, userID, apiKeyID, accountID, groupID int64, prefix, tag string, ts time.Time, ok, errs int) {
	t.Helper()
	for i := 0; i < ok; i++ {
		_, err := db.ExecContext(ctx, `
			INSERT INTO usage_logs (
				user_id, api_key_id, account_id, request_id, model,
				input_tokens, output_tokens, cache_creation_tokens, cache_read_tokens,
				actual_cost, stream, duration_ms, first_token_ms, created_at,
				group_id, rate_multiplier, request_type, requested_model
			) VALUES ($1,$2,$3,$4,'gpt-5',100,200,0,900,0.001,true,3000,1200,$5,$6,1.0,0,'gpt-5')`,
			userID, apiKeyID, accountID, fmt.Sprintf("%s-ok-%s-%d", prefix, tag, i), ts, groupID)
		require.NoError(t, err)
	}
	for i := 0; i < errs; i++ {
		_, err := db.ExecContext(ctx, `
			INSERT INTO ops_error_logs (
				request_id, user_id, api_key_id, account_id, group_id, platform, model,
				stream, error_phase, error_type, severity, status_code, error_message,
				error_source, error_owner, upstream_status_code, upstream_error_message,
				created_at, is_count_tokens, request_type
			) VALUES ($1,$2,$3,$4,$5,'openai','gpt-5',true,'upstream','upstream_error','P2',500,
				'it upstream failure','upstream','provider',500,'it upstream failure',$6,false,0)`,
			fmt.Sprintf("%s-err-%s-%d", prefix, tag, i), userID, apiKeyID, accountID, groupID, ts)
		require.NoError(t, err)
	}
}

type rawWindow struct {
	success         int64
	errors          int64
	cacheRate       float64
	ttftAvg         *float64
	ttftP50         *int64
	ttftSamples     int64
	durationAvg     *float64
	durationP50     *int64
	durationSamples int64
	buckets         map[time.Time]*rawBucket
}

type rawBucket struct {
	success int64
	errors  int64
}

var histogramBounds = []int64{50, 100, 250, 500, 1000, 2000, 3000, 5000, 8000, 10000, 15000, 30000, 60000, 120000, 300000, 600000, 2147483647}

func histogramBound(v int64) int64 {
	for _, bound := range histogramBounds {
		if v <= bound {
			return bound
		}
	}
	return histogramBounds[len(histogramBounds)-1]
}

func histogramPercentile(samples []int64, p float64) *int64 {
	if len(samples) == 0 {
		return nil
	}
	counts := map[int64]int64{}
	for _, v := range samples {
		counts[histogramBound(v)]++
	}
	keys := make([]int64, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	target := int64(float64(len(samples))*p + 0.999999)
	var cumulative int64
	for _, k := range keys {
		cumulative += counts[k]
		if cumulative >= target {
			v := k
			return &v
		}
	}
	v := keys[len(keys)-1]
	return &v
}

func readRawWindow(t *testing.T, ctx context.Context, db *sql.DB, groupID int64, prefix string, start, end time.Time, target time.Duration) rawWindow {
	t.Helper()
	out := rawWindow{buckets: map[time.Time]*rawBucket{}}
	rows, err := db.QueryContext(ctx, `
		SELECT request_id, created_at, input_tokens, cache_creation_tokens, cache_read_tokens, first_token_ms, duration_ms
		FROM usage_logs
		WHERE group_id = $1 AND request_id LIKE $2 AND created_at >= $3 AND created_at < $4
		  AND COALESCE(request_type, 0) NOT IN (4, 6) AND actual_cost > 0`, groupID, prefix+"%", start, end)
	require.NoError(t, err)
	defer rows.Close()
	seen := map[string]bool{}
	var denom, cacheRead, firstSum, firstCount int64
	var durationSum, durationCount int64
	var firstSamples []int64
	var durationSamples []int64
	for rows.Next() {
		var requestID string
		var createdAt time.Time
		var input, cacheCreation, cacheReadTokens int64
		var firstToken, duration sql.NullInt64
		require.NoError(t, rows.Scan(&requestID, &createdAt, &input, &cacheCreation, &cacheReadTokens, &firstToken, &duration))
		if seen[requestID] {
			continue
		}
		seen[requestID] = true
		out.success++
		bucket := createdAt.UTC().Truncate(target)
		if out.buckets[bucket] == nil {
			out.buckets[bucket] = &rawBucket{}
		}
		out.buckets[bucket].success++
		denom += input + cacheCreation + cacheReadTokens
		cacheRead += cacheReadTokens
		if firstToken.Valid {
			firstSum += firstToken.Int64
			firstCount++
			firstSamples = append(firstSamples, firstToken.Int64)
		}
		if duration.Valid {
			durationSum += duration.Int64
			durationCount++
			durationSamples = append(durationSamples, duration.Int64)
		}
	}
	require.NoError(t, rows.Err())
	if denom > 0 {
		out.cacheRate = float64(cacheRead) / float64(denom)
	}
	if firstCount > 0 {
		avg := float64(firstSum) / float64(firstCount)
		out.ttftAvg = &avg
	}
	out.ttftSamples = firstCount
	out.ttftP50 = histogramPercentile(firstSamples, 0.50)
	if durationCount > 0 {
		avg := float64(durationSum) / float64(durationCount)
		out.durationAvg = &avg
	}
	out.durationSamples = durationCount
	out.durationP50 = histogramPercentile(durationSamples, 0.50)

	errRows, err := db.QueryContext(ctx, `
		SELECT request_id, created_at
		FROM ops_error_logs
		WHERE group_id = $1 AND request_id LIKE $2 AND created_at >= $3 AND created_at < $4
		  AND NOT is_count_tokens AND (COALESCE(status_code, 0) >= 400 OR error_type = 'cyber_policy')`,
		groupID, prefix+"%", start, end)
	require.NoError(t, err)
	defer errRows.Close()
	seenErr := map[string]bool{}
	for errRows.Next() {
		var requestID string
		var createdAt time.Time
		require.NoError(t, errRows.Scan(&requestID, &createdAt))
		if seenErr[requestID] {
			continue
		}
		seenErr[requestID] = true
		out.errors++
		bucket := createdAt.UTC().Truncate(target)
		if out.buckets[bucket] == nil {
			out.buckets[bucket] = &rawBucket{}
		}
		out.buckets[bucket].errors++
	}
	require.NoError(t, errRows.Err())
	return out
}

func compareMatrixToRaw(t *testing.T, ctx context.Context, db *sql.DB, matrix *service.ChannelMonitorV2Matrix, filter service.ChannelMonitorV2Filter, groupID int64, prefix string, target time.Duration) {
	t.Helper()
	var row *service.ChannelMonitorV2MatrixRow
	for i := range matrix.Items {
		if matrix.Items[i].GroupID != nil && *matrix.Items[i].GroupID == groupID {
			row = &matrix.Items[i]
			break
		}
	}
	require.NotNil(t, row, "matrix row for test group")
	raw := readRawWindow(t, ctx, db, groupID, prefix, filter.Start, filter.End, target)

	require.Equal(t, raw.success, row.Metrics.SuccessRequests, "success")
	require.Equal(t, raw.errors, row.Metrics.ErrorRequests, "errors")
	require.Equal(t, raw.success+raw.errors, row.Metrics.RequestCount, "request count")
	if raw.success+raw.errors > 0 {
		require.InDelta(t, float64(raw.success)/float64(raw.success+raw.errors), row.Metrics.SuccessRate, 0.0001, "success rate")
		require.InDelta(t, float64(raw.errors)/float64(raw.success+raw.errors), row.Metrics.ErrorRate, 0.0001, "error rate")
	}
	require.InDelta(t, raw.cacheRate, row.Metrics.CacheRate, 0.0001, "cache rate")
	require.Equal(t, raw.ttftSamples, row.Metrics.TTFT.SampleCount, "ttft sample count")
	if raw.ttftAvg != nil {
		require.NotNil(t, row.Metrics.TTFT.AvgMs)
		require.InDelta(t, *raw.ttftAvg, *row.Metrics.TTFT.AvgMs, 0.01, "ttft average")
	}
	if raw.ttftP50 != nil {
		require.NotNil(t, row.Metrics.TTFT.P50Ms)
		require.Equal(t, *raw.ttftP50, *row.Metrics.TTFT.P50Ms, "ttft p50 from merged histogram")
	}
	require.Equal(t, raw.durationSamples, row.Metrics.Duration.SampleCount, "duration sample count")
	if raw.durationAvg != nil {
		require.NotNil(t, row.Metrics.Duration.AvgMs)
		require.InDelta(t, *raw.durationAvg, *row.Metrics.Duration.AvgMs, 0.01, "duration average")
	}
	if raw.durationP50 != nil {
		require.NotNil(t, row.Metrics.Duration.P50Ms)
		require.Equal(t, *raw.durationP50, *row.Metrics.Duration.P50Ms, "duration p50 from merged histogram")
	}

	// Bucket count and boundaries: the API must return exactly the raw target
	// buckets with traffic, with matching success/error counts.
	require.Len(t, row.Buckets, len(raw.buckets), "bucket count")
	for _, bucket := range row.Buckets {
		key := bucket.BucketStart.UTC().Truncate(target)
		rawBucket := raw.buckets[key]
		require.NotNilf(t, rawBucket, "unexpected bucket %s", bucket.BucketStart)
		require.Equal(t, rawBucket.success, bucket.Metrics.SuccessRequests, "bucket success %s", bucket.BucketStart)
		require.Equal(t, rawBucket.errors, bucket.Metrics.ErrorRequests, "bucket errors %s", bucket.BucketStart)
		expectedStatus := service.ChannelMonitorV2BucketDataStatus(
			key, key.Add(target), matrix.Coverage.CoverageStart, matrix.Coverage.DataThrough, matrix.Coverage.RetentionStart,
		)
		require.Equal(t, expectedStatus, bucket.DataStatus, "bucket data status %s", bucket.BucketStart)
		expectedInsufficient := bucket.Metrics.RequestCount > 0 && bucket.Metrics.RequestCount < bucket.Health.MinimumSample
		require.Equal(t, expectedInsufficient, bucket.Health.InsufficientSamples, "bucket insufficient %s", bucket.BucketStart)
	}
}
