package handler

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// tokenActivityPeriods maps the dashboard period switch to a window length.
// The heatmap always renders daily cells, so the period decides how far back
// the daily series reaches.
var tokenActivityPeriods = map[string]time.Duration{
	"day":   24 * time.Hour,
	"week":  7 * 24 * time.Hour,
	"month": 31 * 24 * time.Hour,
	"year":  366 * 24 * time.Hour,
}

// TokenActivity handles the "Token activity" heatmap data.
// GET /api/v1/usage/dashboard/token-activity?period=day|week|month|year
func (h *UsageHandler) TokenActivity(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}

	period := c.DefaultQuery("period", "year")
	window, ok := tokenActivityPeriods[period]
	if !ok {
		response.BadRequest(c, "Invalid period")
		return
	}

	// The daily buckets follow the user timezone, so the window boundaries
	// must be computed in the same zone.
	userTZ := c.Query("timezone")
	now := timezone.NowInUserLocation(userTZ)
	localMidnight := timezone.StartOfDayInUserLocation(now, userTZ)
	end := localMidnight.Add(24 * time.Hour)
	start := end.Add(-window)

	activity, err := h.usageService.GetUserTokenActivity(c.Request.Context(), subject.UserID, start, end)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	// The trailing streak must stop at today: when the user has not been
	// active today the streak is already broken, even though the window ends
	// with yesterday's activity.
	today := localMidnight.Format("2006-01-02")
	if len(activity.Days) > 0 && activity.Days[len(activity.Days)-1].Date != today {
		activity.Stats.CurrentStreak = 0
	}

	response.Success(c, gin.H{
		"period":     period,
		"start_date": start.Format("2006-01-02"),
		"end_date":   end.Add(-24 * time.Hour).Format("2006-01-02"),
		"stats":      activity.Stats,
		"days":       activity.Days,
	})
}
