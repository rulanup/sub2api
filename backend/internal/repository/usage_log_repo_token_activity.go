package repository

import (
	"context"
	"fmt"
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
