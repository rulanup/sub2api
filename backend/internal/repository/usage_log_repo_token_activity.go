package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

// TokenActivityDay is one calendar day of token activity.
type TokenActivityDay = usagestats.TokenActivityDay

// GetUserTokenActivity returns the per-day token totals of one user across
// [startTime, endTime) together with the summary statistics the heatmap
// header needs (total, peak, current and longest active-day streak).
//
// A day counts as active when it carries at least one billed request. Rows
// without any charge (failed requests leave a zero-token placeholder behind)
// are filtered out so an idle-but-failing day does not count as activity.
//
// Days are grouped in the configured usage timezone so the calendar days
// match what the user sees; this mirrors GetDailyStatsAggregated.
func (r *usageLogRepository) GetUserTokenActivity(ctx context.Context, userID int64, startTime, endTime time.Time) (*usagestats.TokenActivity, error) {
	if userID <= 0 {
		return &usagestats.TokenActivity{Days: []usagestats.TokenActivityDay{}}, nil
	}

	rows, err := r.sql.QueryContext(ctx, `
		SELECT TO_CHAR(created_at AT TIME ZONE $4, 'YYYY-MM-DD') AS date,
		       COUNT(*) AS requests,
		       COALESCE(SUM(input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens), 0) AS tokens
		FROM usage_logs
		WHERE user_id = $1 AND created_at >= $2 AND created_at < $3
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

	return &usagestats.TokenActivity{Days: days, Stats: computeTokenActivityStats(days)}, nil
}

// computeTokenActivityStats derives the header metrics from the daily series.
// The series is sorted by date ascending and contains only days that carried
// traffic, so a missing calendar day breaks a streak instead of being skipped.
func computeTokenActivityStats(days []usagestats.TokenActivityDay) usagestats.TokenActivityStats {
	stats := usagestats.TokenActivityStats{}
	if len(days) == 0 {
		return stats
	}

	// Streaks need the calendar distance between neighbours, so parse dates once.
	parsed := make([]time.Time, len(days))
	for i, day := range days {
		if t, err := time.Parse("2006-01-02", day.Date); err == nil {
			parsed[i] = t
		}
	}

	run := 0
	var previous time.Time
	for i, day := range days {
		stats.TotalTokens += day.Tokens
		if day.Tokens > stats.PeakTokens {
			stats.PeakTokens = day.Tokens
		}
		if day.Requests > 0 {
			stats.ActiveDays++
		}

		if parsed[i].IsZero() {
			// Unparseable dates cannot anchor a streak; treat them as isolated days.
			run = 0
			previous = time.Time{}
			continue
		}
		if !previous.IsZero() && parsed[i].Sub(previous) == 24*time.Hour {
			run++
		} else {
			run = 1
		}
		if run > stats.LongestStreak {
			stats.LongestStreak = run
		}
		previous = parsed[i]
	}

	// The current streak is the trailing run of consecutive active days at the
	// end of the window: walk back from the last day while the calendar
	// distance to the next day stays exactly one day.
	trailing := 0
	for i := len(parsed) - 1; i >= 0; i-- {
		if parsed[i].IsZero() {
			break
		}
		if trailing > 0 {
			// The neighbour already accepted into the run is the next index.
			next := parsed[i+1]
			if next.Sub(parsed[i]) != 24*time.Hour {
				break
			}
		}
		trailing++
	}
	stats.CurrentStreak = trailing

	return stats
}
