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

	activity *usagestats.TokenActivity
	called   bool
	userID   int64
}

func (s *tokenActivityRepoStub) GetUserTokenActivity(
	ctx context.Context, userID int64, startTime, endTime time.Time, granularity string,
) (*usagestats.TokenActivity, error) {
	s.called = true
	s.userID = userID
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

func TestTokenActivityReturnsDailySeries(t *testing.T) {
	repo := &tokenActivityRepoStub{activity: &usagestats.TokenActivity{
		Days: []usagestats.TokenActivityDay{
			{Date: "2026-01-01", Tokens: 100, Requests: 2},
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

	var body struct {
		Data struct {
			Period  string                        `json:"period"`
			Days    []usagestats.TokenActivityDay `json:"days"`
			Stats   usagestats.TokenActivityStats `json:"stats"`
			EndDate string                        `json:"end_date"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Equal(t, "year", body.Data.Period)
	require.Len(t, body.Data.Days, 1)
	require.Equal(t, int64(100), body.Data.Stats.TotalTokens)
	require.NotEmpty(t, body.Data.EndDate)
}

func TestTokenActivityRejectsUnknownPeriod(t *testing.T) {
	repo := &tokenActivityRepoStub{activity: &usagestats.TokenActivity{}}
	router := newTokenActivityTestRouter(repo)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/usage/dashboard/token-activity?period=decade", nil)
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.False(t, repo.called, "an invalid period must not trigger a query")
}

func TestTokenActivityResetsCurrentStreakWhenTodayIsIdle(t *testing.T) {
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	repo := &tokenActivityRepoStub{activity: &usagestats.TokenActivity{
		Days: []usagestats.TokenActivityDay{
			{Date: yesterday, Tokens: 100, Requests: 2},
		},
		Stats: usagestats.TokenActivityStats{TotalTokens: 100, CurrentStreak: 1},
	}}
	router := newTokenActivityTestRouter(repo)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/usage/dashboard/token-activity?period=month", nil)
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusOK, recorder.Code)

	var body struct {
		Data struct {
			Stats usagestats.TokenActivityStats `json:"stats"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Equal(t, 0, body.Data.Stats.CurrentStreak, "a day without activity breaks the streak")
}
