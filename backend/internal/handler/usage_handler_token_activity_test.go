package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// tokenActivityRepoStub implements only the narrow token activity reader, so
// the service can pick it up through the type assertion.
type tokenActivityRepoStub struct {
	service.UsageLogRepository

	activity      *usagestats.TokenActivity
	called        bool
	userID        int64
	bucketSeconds int
	start         time.Time
	end           time.Time
}

func (s *tokenActivityRepoStub) GetUserTokenActivity(
	ctx context.Context, userID int64, startTime, endTime time.Time, granularity string,
) (*usagestats.TokenActivity, error) {
	s.called = true
	s.userID = userID
	return s.activity, nil
}

func (s *tokenActivityRepoStub) GetTokenActivityBuckets(
	ctx context.Context, userID int64, start, end time.Time, bucketSeconds int, tz string,
) (*usagestats.TokenActivity, error) {
	s.called = true
	s.userID = userID
	s.bucketSeconds = bucketSeconds
	s.start = start
	s.end = end
	return s.activity, nil
}

func newTokenActivityTestRouter(repo *tokenActivityRepoStub) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	usageSvc := service.NewUsageService(repo, nil, nil, nil)
	h := NewUsageHandler(usageSvc, nil, nil, nil, nil)
	router.GET("/usage/dashboard/token-activity", func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 42})
		h.TokenActivity(c)
	})
	return router
}

type tokenActivityResponse struct {
	Data struct {
		StartTime     time.Time                        `json:"start_time"`
		EndTime       time.Time                        `json:"end_time"`
		Granularity   string                           `json:"granularity"`
		BucketSeconds int                              `json:"bucket_seconds"`
		Slots         int                              `json:"slots"`
		Stats         usagestats.TokenActivityStats    `json:"stats"`
		Buckets       []usagestats.TokenActivityBucket `json:"buckets"`
	} `json:"data"`
}

func TestTokenActivityReturnsBuckets(t *testing.T) {
	repo := &tokenActivityRepoStub{activity: &usagestats.TokenActivity{
		Buckets: []usagestats.TokenActivityBucket{
			{Index: 0, Requests: 2, TotalTokens: 100},
		},
		Stats: usagestats.TokenActivityStats{TotalTokens: 100, PeakTokens: 100, ActiveDays: 1},
	}}
	router := newTokenActivityTestRouter(repo)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/usage/dashboard/token-activity?period=year", nil)
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.True(t, repo.called)
	require.Equal(t, int64(42), repo.userID)

	var body tokenActivityResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Len(t, body.Data.Buckets, 1)
	require.Equal(t, int64(100), body.Data.Stats.TotalTokens)
	require.NotZero(t, body.Data.Slots)
}

func TestTokenActivityRejectsInvalidWindow(t *testing.T) {
	repo := &tokenActivityRepoStub{activity: &usagestats.TokenActivity{}}
	router := newTokenActivityTestRouter(repo)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet,
		"/usage/dashboard/token-activity?start_time=2026-01-02&end_time=2026-01-01", nil)
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.False(t, repo.called)
}

func TestTokenActivityResolvesGranularity(t *testing.T) {
	repo := &tokenActivityRepoStub{activity: &usagestats.TokenActivity{}}
	router := newTokenActivityTestRouter(repo)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet,
		"/usage/dashboard/token-activity?start_time=2026-01-01&end_time=2026-01-02&granularity=5m", nil)
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, 300, repo.bucketSeconds)
}

func TestTokenActivitySplitsWindowBySlots(t *testing.T) {
	repo := &tokenActivityRepoStub{activity: &usagestats.TokenActivity{}}
	router := newTokenActivityTestRouter(repo)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet,
		"/usage/dashboard/token-activity?start_time=2026-01-01&end_time=2026-01-02&slots=96", nil)
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusOK, recorder.Code)
	// 24h / 96 slots = 900s
	require.Equal(t, 900, repo.bucketSeconds)
}

func TestTokenActivityResetsCurrentStreakWhenTodayIsIdle(t *testing.T) {
	now := time.Now()
	yesterday := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location()).AddDate(0, 0, -1)
	repo := &tokenActivityRepoStub{activity: &usagestats.TokenActivity{
		Buckets: []usagestats.TokenActivityBucket{
			{Index: 0, StartTime: yesterday, Requests: 2, TotalTokens: 100},
		},
		Stats: usagestats.TokenActivityStats{TotalTokens: 100, CurrentStreak: 1},
	}}
	router := newTokenActivityTestRouter(repo)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/usage/dashboard/token-activity?period=month", nil)
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusOK, recorder.Code)

	var body tokenActivityResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Equal(t, 0, body.Data.Stats.CurrentStreak, "a day without activity breaks the streak")
}
