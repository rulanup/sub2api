package handler

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// tokenActivityGranularitySeconds maps a granularity id to its bucket width.
// "1M" is handled separately (calendar months, bucket width 0).
var tokenActivityGranularitySeconds = map[string]int{
	"1m":  60,
	"5m":  300,
	"15m": 900,
	"30m": 1800,
	"1h":  3600,
	"1d":  86400,
	"1w":  7 * 86400,
}

// tokenActivityLegacyPeriods keeps the old ?period=... switch working.
var tokenActivityLegacyPeriods = map[string]time.Duration{
	"day":   24 * time.Hour,
	"week":  7 * 24 * time.Hour,
	"month": 30 * 24 * time.Hour,
	"year":  365 * 24 * time.Hour,
}

// resolveTokenActivityBucketSeconds turns a granularity id (or "auto") into a
// bucket width in seconds. 0 means "calendar month".
func resolveTokenActivityBucketSeconds(granularity string, span time.Duration) int {
	if granularity == "1M" {
		return 0
	}
	if seconds, ok := tokenActivityGranularitySeconds[granularity]; ok {
		return seconds
	}
	// auto: pick a bucket that keeps the grid readable for the span.
	switch {
	case span <= 2*24*time.Hour:
		return 300
	case span <= 31*24*time.Hour:
		return 3600
	default:
		return 86400
	}
}

func parseTokenActivityTime(value string, loc *time.Location) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.In(loc), nil
	}
	return time.ParseInLocation("2006-01-02", value, loc)
}

// parseTokenActivityWindow resolves the [start, end) window from either an
// explicit start_time/end_time pair or the legacy period switch.
func parseTokenActivityWindow(c *gin.Context, now time.Time, loc *time.Location) (time.Time, time.Time, error) {
	startStr := strings.TrimSpace(c.Query("start_time"))
	endStr := strings.TrimSpace(c.Query("end_time"))
	if startStr != "" && endStr != "" {
		start, err := parseTokenActivityTime(startStr, loc)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		end, err := parseTokenActivityTime(endStr, loc)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		if !end.After(start) {
			return time.Time{}, time.Time{}, errInvalidTokenActivityWindow
		}
		return start, end, nil
	}

	period := c.DefaultQuery("period", "year")
	window, ok := tokenActivityLegacyPeriods[period]
	if !ok {
		return time.Time{}, time.Time{}, errInvalidTokenActivityWindow
	}
	localMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	end := localMidnight.Add(24 * time.Hour)
	return end.Add(-window), end, nil
}

type tokenActivityWindowError struct{ message string }

func (e tokenActivityWindowError) Error() string { return e.message }

var errInvalidTokenActivityWindow = tokenActivityWindowError{message: "invalid time window"}

// TokenActivity handles the "Token activity" heatmap data.
// GET /api/v1/usage/dashboard/token-activity
//
// Query: start_time, end_time (RFC3339 or YYYY-MM-DD), timezone (IANA),
// granularity (1m|5m|15m|30m|1h|1d|1w|1M|auto), slots (alternative to
// granularity: split the window into N even buckets), or the legacy
// period=day|week|month|year switch.
func (h *UsageHandler) TokenActivity(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}

	userTZ := c.Query("timezone")
	now := timezone.NowInUserLocation(userTZ)
	loc := now.Location()

	start, end, err := parseTokenActivityWindow(c, now, loc)
	if err != nil {
		response.BadRequest(c, "Invalid time window")
		return
	}

	span := end.Sub(start)
	bucketSeconds := resolveTokenActivityBucketSeconds(c.DefaultQuery("granularity", "auto"), span)

	if slotsStr := strings.TrimSpace(c.Query("slots")); slotsStr != "" {
		slots, convErr := strconv.Atoi(slotsStr)
		if convErr != nil || slots < 1 || slots > 2000 {
			response.BadRequest(c, "Invalid slots")
			return
		}
		bucketSeconds = int(span.Seconds()) / slots
		if bucketSeconds < 1 {
			bucketSeconds = 1
		}
	}

	activity, err := h.usageService.GetTokenActivityBuckets(c.Request.Context(), subject.UserID, start, end, bucketSeconds, userTZ)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	// The trailing streak must stop at today: when the user has not been
	// active today the streak is already broken, even though the window ends
	// with yesterday's activity.
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).Format("2006-01-02")
	if len(activity.Buckets) > 0 {
		last := activity.Buckets[len(activity.Buckets)-1].StartTime.In(loc).Format("2006-01-02")
		if last != today {
			activity.Stats.CurrentStreak = 0
		}
	}

	slots := 0
	if bucketSeconds > 0 {
		slots = int(math.Ceil(span.Seconds() / float64(bucketSeconds)))
	}

	response.Success(c, gin.H{
		"start_time":     start,
		"end_time":       end,
		"granularity":    c.DefaultQuery("granularity", "auto"),
		"bucket_seconds": bucketSeconds,
		"slots":          slots,
		"timezone":       userTZ,
		"stats":          activity.Stats,
		"buckets":        activity.Buckets,
	})
}
