package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

func TestComputeTokenActivityStats(t *testing.T) {
	days := []usagestats.TokenActivityDay{
		{Date: "2026-01-01", Tokens: 100, Requests: 2},
		{Date: "2026-01-02", Tokens: 300, Requests: 4},
		{Date: "2026-01-03", Tokens: 50, Requests: 1},
		{Date: "2026-01-06", Tokens: 200, Requests: 3},
		{Date: "2026-01-07", Tokens: 400, Requests: 5},
		{Date: "2026-01-08", Tokens: 10, Requests: 1},
	}

	stats := usagestats.ComputeTokenActivityStats(days)
	require.Equal(t, int64(1060), stats.TotalTokens)
	require.Equal(t, int64(400), stats.PeakTokens)
	require.Equal(t, 6, stats.ActiveDays)
	// Longest run is Jan 6-8 (3 days); Jan 1-3 is a 3 day run as well.
	require.Equal(t, 3, stats.LongestStreak)
	// The trailing run ends at the last day, so it covers Jan 6-8.
	require.Equal(t, 3, stats.CurrentStreak)
}

func TestComputeTokenActivityStatsBreaksStreakOnGap(t *testing.T) {
	days := []usagestats.TokenActivityDay{
		{Date: "2026-01-01", Tokens: 10, Requests: 1},
		{Date: "2026-01-02", Tokens: 10, Requests: 1},
		// Jan 3 has no traffic: it is absent from the series and breaks the run.
		{Date: "2026-01-04", Tokens: 10, Requests: 1},
	}

	stats := usagestats.ComputeTokenActivityStats(days)
	require.Equal(t, 2, stats.LongestStreak)
	// The trailing run only covers the single day before the window ends.
	require.Equal(t, 1, stats.CurrentStreak)
}

func TestComputeTokenActivityStatsEmpty(t *testing.T) {
	stats := usagestats.ComputeTokenActivityStats(nil)
	require.Equal(t, int64(0), stats.TotalTokens)
	require.Equal(t, int64(0), stats.PeakTokens)
	require.Equal(t, 0, stats.CurrentStreak)
	require.Equal(t, 0, stats.LongestStreak)
	require.Equal(t, 0, stats.ActiveDays)
}

func TestComputeTokenActivityStatsIgnoresUnparseableDates(t *testing.T) {
	days := []usagestats.TokenActivityDay{
		{Date: "not-a-date", Tokens: 10, Requests: 1},
		{Date: "2026-01-01", Tokens: 20, Requests: 1},
	}

	stats := usagestats.ComputeTokenActivityStats(days)
	require.Equal(t, int64(30), stats.TotalTokens)
	// The broken date cannot anchor a streak, so each day stands alone.
	require.Equal(t, 1, stats.LongestStreak)
}
