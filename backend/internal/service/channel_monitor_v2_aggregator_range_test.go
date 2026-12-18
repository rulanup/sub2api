package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestChannelMonitorV2OverlapRange(t *testing.T) {
	now := time.Date(2026, 8, 8, 12, 0, 0, 0, time.UTC)

	// Normal trailing overlap.
	start, end, incomplete := channelMonitorV2OverlapRange(now, now.Add(-2*time.Minute))
	require.Equal(t, now.Add(-channelMonitorV2RecentOverlap), start)
	require.Equal(t, now, end)
	require.False(t, incomplete)

	// Paused for two hours: recompute the whole gap in one tick.
	start, end, incomplete = channelMonitorV2OverlapRange(now, now.Add(-2*time.Hour))
	require.Equal(t, now.Add(-2*time.Hour), start)
	require.Equal(t, now, end)
	require.False(t, incomplete)

	// Paused for longer than the cap: one bounded chunk, still behind.
	start, end, incomplete = channelMonitorV2OverlapRange(now, now.Add(-30*24*time.Hour))
	require.Equal(t, now.Add(-30*24*time.Hour), start)
	require.Equal(t, start.Add(channelMonitorV2MaxCatchUp), end)
	require.True(t, incomplete)

	// The next tick continues exactly where the previous one stopped.
	nextStart, nextEnd, nextIncomplete := channelMonitorV2OverlapRange(now, end)
	require.Equal(t, end, nextStart)
	require.Equal(t, end.Add(channelMonitorV2MaxCatchUp), nextEnd)
	require.True(t, nextIncomplete)

	// Future watermark cannot move the start past now.
	start, end, incomplete = channelMonitorV2OverlapRange(now, now.Add(time.Hour))
	require.Equal(t, now.Add(-channelMonitorV2RecentOverlap), start)
	require.Equal(t, now, end)
	require.False(t, incomplete)
}

func TestChannelMonitorV2RecordDataThroughNeverMovesBack(t *testing.T) {
	s := NewChannelMonitorV2Aggregator(nil, nil, nil)
	now := time.Date(2026, 8, 8, 12, 0, 0, 0, time.UTC)
	s.recordDataThrough(now)
	require.Equal(t, now, s.dataThrough)
	require.True(t, s.hasAggregated)
	s.recordDataThrough(now.Add(-time.Hour))
	require.Equal(t, now, s.dataThrough)
	s.recordDataThrough(now.Add(time.Minute))
	require.Equal(t, now.Add(time.Minute), s.dataThrough)
}
