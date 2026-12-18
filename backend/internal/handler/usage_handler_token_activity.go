package handler

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// TokenActivity handles the "Token activity" heatmap data.
// GET /api/v1/usage/dashboard/token-activity?period=day|week|month|year
func (h *UsageHandler) TokenActivity(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}

	period := c.DefaultQuery("period", "year")
	spec, ok := usagestats.TokenActivityPeriods[period]
	if !ok {
		response.BadRequest(c, "Invalid period")
		return
	}

	// The buckets follow the user timezone, so the window boundaries must be
	// computed in the same zone.
	userTZ := c.Query("timezone")
	now := timezone.NowInUserLocation(userTZ)
	localMidnight := timezone.StartOfDayInUserLocation(now, userTZ)
	end := localMidnight.Add(24 * time.Hour)
	start := end.Add(-spec.Window)

	activity, err := h.usageService.GetUserTokenActivity(c.Request.Context(), subject.UserID, start, end, spec.Granularity)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	// The trailing streak must stop at today: when the user has not been
	// active today the streak is already broken, even though the window ends
	// with yesterday's activity.
	today := localMidnight.Format("2006-01-02")
	if len(activity.Days) > 0 {
		last := activity.Days[len(activity.Days)-1].Date
		if len(last) > 10 {
			last = last[:10]
		}
		if last != today {
			activity.Stats.CurrentStreak = 0
		}
	}

	response.Success(c, gin.H{
		"period":      period,
		"granularity": spec.Granularity,
		"start_date":  start.Format("2006-01-02"),
		"end_date":    end.Add(-24 * time.Hour).Format("2006-01-02"),
		"stats":       activity.Stats,
		"days":        activity.Days,
	})
}
