package repository

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

// TokenActivityDay is one bucket of token activity (a day or an hour).
type TokenActivityDay = usagestats.TokenActivityDay

// tokenActivityDateFormats maps the bucket granularity to a PostgreSQL TO_CHAR
// pattern. Both patterns sort chronologically as plain strings.
var tokenActivityDateFormats = map[string]string{
	"day":  "YYYY-MM-DD",
	"hour": "YYYY-MM-DD HH24:00",
}

// GetUserTokenActivity returns the per-bucket token totals across
// [startTime, endTime) together with the summary statistics the heatmap header
// needs (total, peak, current and longest active-day streak).
//
// A bucket counts as active when it carries at least one billed request. Rows
// without any charge (failed requests leave a zero-token placeholder behind)
// are filtered out so an idle-but-failing day does not count as activity.
//
// A non-positive userID means "all users": the admin dashboard renders the
// same heatmap for the whole site.
//
// Buckets are grouped in the configured usage timezone so the calendar days
// match what the user sees; this mirrors GetDailyStatsAggregated.
func (r *usageLogRepository) GetUserTokenActivity(ctx context.Context, userID int64, startTime, endTime time.Time, granularity string) (*usagestats.TokenActivity, error) {
	dateFormat, ok := tokenActivityDateFormats[granularity]
	if !ok {
		granularity = "day"
		dateFormat = tokenActivityDateFormats[granularity]
	}

	rows, err := r.sql.QueryContext(ctx, `
		SELECT TO_CHAR(created_at AT TIME ZONE $4, '`+dateFormat+`') AS date,
		       COUNT(*) AS requests,
		       COALESCE(SUM(input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens), 0) AS tokens
		FROM usage_logs
		WHERE ($1 = 0 OR user_id = $1) AND created_at >= $2 AND created_at < $3
		  AND actual_cost > 0
		GROUP BY 1
		ORDER BY 1
	`, userID, startTime, endTime, resolveUsageStatsTimezone())
	if err != nil {
		return nil, fmt.Errorf("get user token activity: %w", err)
	}
	defer func() { _ = rows.Close() }()

	days := make([]usagestats.TokenActivityDay, 0, 64)
	for rows.Next() {
		var day usagestats.TokenActivityDay
		if err := rows.Scan(&day.Date, &day.Requests, &day.Tokens); err != nil {
			return nil, fmt.Errorf("scan user token activity: %w", err)
		}
		days = append(days, day)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user token activity: %w", err)
	}

	return &usagestats.TokenActivity{
		Granularity: granularity,
		Days:        days,
		Stats:       usagestats.ComputeTokenActivityStats(tokenActivityDaysForStats(days, granularity)),
	}, nil
}

// GetTokenActivityBuckets returns the fine-grained token activity series for
// [start, end). bucketSeconds is the width of one bucket; a non-positive value
// groups by calendar month instead (the "1M" granularity).
//
// A non-positive userID means "all users".
func (r *usageLogRepository) GetTokenActivityBuckets(ctx context.Context, userID int64, start, end time.Time, bucketSeconds int, tz string) (*usagestats.TokenActivity, error) {
	if bucketSeconds > 0 {
		return r.getTokenActivitySecondBuckets(ctx, userID, start, end, bucketSeconds)
	}
	return r.getTokenActivityMonthBuckets(ctx, userID, start, end, tz)
}

// getTokenActivitySecondBuckets buckets the rows by a fixed number of seconds.
func (r *usageLogRepository) getTokenActivitySecondBuckets(ctx context.Context, userID int64, start, end time.Time, bucketSeconds int) (*usagestats.TokenActivity, error) {
	rows, err := r.sql.QueryContext(ctx, `
		SELECT FLOOR(EXTRACT(EPOCH FROM (created_at - $1)) / $2)::bigint AS bucket,
		       COUNT(*) AS requests,
		       COALESCE(SUM(input_tokens), 0) AS input_tokens,
		       COALESCE(SUM(output_tokens), 0) AS output_tokens,
		       COALESCE(SUM(cache_read_tokens), 0) AS cache_read_tokens,
		       COALESCE(SUM(cache_creation_tokens), 0) AS cache_write_tokens,
		       COALESCE(SUM(input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens), 0) AS total_tokens,
		       COALESCE(SUM(actual_cost), 0) AS cost
		FROM usage_logs
		WHERE ($3 = 0 OR user_id = $3) AND created_at >= $1 AND created_at < $4
		  AND actual_cost > 0
		GROUP BY 1
		ORDER BY 1
	`, start, bucketSeconds, userID, end)
	if err != nil {
		return nil, fmt.Errorf("get token activity buckets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	buckets := make([]usagestats.TokenActivityBucket, 0, 128)
	for rows.Next() {
		var index int64
		var bucket usagestats.TokenActivityBucket
		if err := rows.Scan(&index, &bucket.Requests, &bucket.InputTokens, &bucket.OutputTokens,
			&bucket.CacheReadTokens, &bucket.CacheWriteTokens, &bucket.TotalTokens, &bucket.Cost); err != nil {
			return nil, fmt.Errorf("scan token activity bucket: %w", err)
		}
		bucket.Index = int(index)
		bucket.StartTime = start.Add(time.Duration(index) * time.Duration(bucketSeconds) * time.Second)
		bucket.EndTime = bucket.StartTime.Add(time.Duration(bucketSeconds) * time.Second)
		buckets = append(buckets, bucket)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate token activity buckets: %w", err)
	}

	return &usagestats.TokenActivity{
		Granularity: "second",
		Buckets:     buckets,
		Stats:       tokenActivityStatsFromBuckets(buckets),
	}, nil
}

// getTokenActivityMonthBuckets groups the rows by calendar month in tz.
func (r *usageLogRepository) getTokenActivityMonthBuckets(ctx context.Context, userID int64, start, end time.Time, tz string) (*usagestats.TokenActivity, error) {
	rows, err := r.sql.QueryContext(ctx, `
		SELECT (EXTRACT(YEAR FROM created_at AT TIME ZONE $4)::int * 12
		        + EXTRACT(MONTH FROM created_at AT TIME ZONE $4)::int) - $5 AS bucket,
		       COUNT(*) AS requests,
		       COALESCE(SUM(input_tokens), 0) AS input_tokens,
		       COALESCE(SUM(output_tokens), 0) AS output_tokens,
		       COALESCE(SUM(cache_read_tokens), 0) AS cache_read_tokens,
		       COALESCE(SUM(cache_creation_tokens), 0) AS cache_write_tokens,
		       COALESCE(SUM(input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens), 0) AS total_tokens,
		       COALESCE(SUM(actual_cost), 0) AS cost
		FROM usage_logs
		WHERE ($1 = 0 OR user_id = $1) AND created_at >= $2 AND created_at < $3
		  AND actual_cost > 0
		GROUP BY 1
		ORDER BY 1
	`, userID, start, end, tz, start.Year()*12+int(start.Month())-1)
	if err != nil {
		return nil, fmt.Errorf("get token activity month buckets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	buckets := make([]usagestats.TokenActivityBucket, 0, 12)
	for rows.Next() {
		var index int64
		var bucket usagestats.TokenActivityBucket
		if err := rows.Scan(&index, &bucket.Requests, &bucket.InputTokens, &bucket.OutputTokens,
			&bucket.CacheReadTokens, &bucket.CacheWriteTokens, &bucket.TotalTokens, &bucket.Cost); err != nil {
			return nil, fmt.Errorf("scan token activity month bucket: %w", err)
		}
		bucket.Index = int(index)
		bucket.StartTime = time.Date(start.Year(), start.Month()+time.Month(index), 1, 0, 0, 0, 0, start.Location())
		bucket.EndTime = bucket.StartTime.AddDate(0, 1, 0)
		buckets = append(buckets, bucket)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate token activity month buckets: %w", err)
	}

	return &usagestats.TokenActivity{
		Granularity: "month",
		Buckets:     buckets,
		Stats:       tokenActivityStatsFromBuckets(buckets),
	}, nil
}

// tokenActivityStatsFromBuckets collapses fine-grained buckets into calendar
// days before the streak maths, because a streak is measured in days.
func tokenActivityStatsFromBuckets(buckets []usagestats.TokenActivityBucket) usagestats.TokenActivityStats {
	byDay := make(map[string]*usagestats.TokenActivityDay)
	order := make([]string, 0, len(buckets))
	for _, bucket := range buckets {
		key := bucket.StartTime.Format("2006-01-02")
		day, ok := byDay[key]
		if !ok {
			day = &usagestats.TokenActivityDay{Date: key}
			byDay[key] = day
			order = append(order, key)
		}
		day.Tokens += bucket.TotalTokens
		day.Requests += bucket.Requests
	}
	sort.Strings(order)
	days := make([]usagestats.TokenActivityDay, 0, len(order))
	for _, key := range order {
		days = append(days, *byDay[key])
	}
	return usagestats.ComputeTokenActivityStats(days)
}

// tokenActivityDaysForStats collapses hour buckets into days before the streak
// maths, because a streak is measured in calendar days.
func tokenActivityDaysForStats(days []usagestats.TokenActivityDay, granularity string) []usagestats.TokenActivityDay {
	if granularity != "hour" {
		return days
	}
	byDay := make(map[string]*usagestats.TokenActivityDay)
	order := make([]string, 0, len(days))
	for _, day := range days {
		key := day.Date
		if len(key) > 10 {
			key = key[:10]
		}
		bucket, ok := byDay[key]
		if !ok {
			bucket = &usagestats.TokenActivityDay{Date: key}
			byDay[key] = bucket
			order = append(order, key)
		}
		bucket.Tokens += day.Tokens
		bucket.Requests += day.Requests
	}
	out := make([]usagestats.TokenActivityDay, 0, len(order))
	for _, key := range order {
		out = append(out, *byDay[key])
	}
	return out
}
