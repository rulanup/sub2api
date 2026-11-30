package handler

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/cursor"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// CursorRunInference serves POST /aiserver.v1.InferenceService/RunInference.
//
// Cursor clients speak a duplex Connect stream, so the protocol work happens in
// internal/pkg/cursor; this method resolves the tenant, runs the stream, and
// bills the turn. Account failover inside a stream is the adapter's job.
func (h *GatewayHandler) CursorRunInference(c *gin.Context) {
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"error": gin.H{"code": 16, "message": "invalid api key"},
		})
		return
	}

	started := time.Now()
	upstream := service.NewCursorUpstream(h.gatewayService, apiKey.GroupID)
	server := &cursor.Server{Upstream: upstream}

	// The group model allowlist is normally enforced by middleware that reads
	// the JSON body. This route carries a live stream instead, so the check
	// moves here: without it any key could reach any model on the group.
	if apiKey.Group != nil && apiKey.Group.ModelAllowlistEnabled() {
		allowlist := apiKey.Group.ModelAllowlist
		server.ValidateModel = func(model string) *cursor.Status {
			if allowlist.Allows(model) {
				return nil
			}
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
			return &cursor.Status{
				Code:    5, // not_found, matching the middleware's 404 for this case
				Message: fmt.Sprintf("model %q is not available for this group", model),
			}
		}
	}

	// The hook fires on the ServeHTTP goroutine before it returns, so a plain
	// variable is enough; no lock is needed and none is taken on the hot path.
	var completion cursor.Completion
	completed := false
	server.OnComplete = func(result cursor.Completion) {
		completion = result
		completed = true
	}

	server.ServeHTTP(c.Writer, c.Request)

	if completed {
		h.recordCursorUsage(c, apiKey, upstream.UsedAccount(), upstream.UpstreamModel(), completion, time.Since(started))
	}
}

// recordCursorUsage submits the billing record for one RunInference turn.
//
// It copies only the billing metadata: the usage queue outlives the request, and
// holding a pointer to the request or its body would keep both alive.
func (h *GatewayHandler) recordCursorUsage(
	c *gin.Context,
	apiKey *service.APIKey,
	account *service.Account,
	upstreamModel string,
	completion cursor.Completion,
	elapsed time.Duration,
) {
	if h.gatewayService == nil || apiKey == nil || account == nil {
		return
	}

	result := service.ForwardResult{
		Usage: service.ClaudeUsage{
			InputTokens:              completion.InputTokens,
			OutputTokens:             completion.OutputTokens,
			CacheReadInputTokens:     completion.CacheReadTokens,
			CacheCreationInputTokens: completion.CacheWriteTokens,
		},
		Model:         completion.Model,
		UpstreamModel: upstreamModel,
		Stream:        true,
		Duration:      elapsed,
	}

	inboundEndpoint := GetInboundEndpoint(c)
	upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
	quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
	sessionID := service.ExtractClientSessionID(c)
	userAgent := c.GetHeader("User-Agent")
	clientIP := ip.GetClientIP(c)
	requestContext := c.Request.Context()
	userID := apiKey.UserID

	h.submitMandatoryUsageRecordTask(requestContext, func(ctx context.Context) {
		if err := h.gatewayService.RecordUsage(ctx, &service.RecordUsageInput{
			Result:           &result,
			APIKey:           apiKey,
			User:             apiKey.User,
			Account:          account,
			InboundEndpoint:  inboundEndpoint,
			UpstreamEndpoint: upstreamEndpoint,
			UserAgent:        userAgent,
			IPAddress:        clientIP,
			SessionID:        sessionID,
			APIKeyService:    h.apiKeyService,
			QuotaPlatform:    quotaPlatform,
		}); err != nil {
			logger.L().With(
				zap.String("component", "handler.gateway.cursor"),
				zap.Int64("user_id", userID),
				zap.Int64("api_key_id", apiKey.ID),
				zap.Int64("account_id", account.ID),
			).Error("cursor.record_usage_failed", zap.Error(err))
		}
	})
}
