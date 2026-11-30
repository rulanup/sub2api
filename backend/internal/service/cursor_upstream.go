package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/cursor"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// cursorMaxAccountAttempts bounds how many accounts one turn may try before the
// client sees an error. Three matches the gateway's own failover appetite while
// keeping the worst-case latency of a broken pool predictable.
const cursorMaxAccountAttempts = 3

// CursorUpstream connects the Cursor RunInference protocol to sub2api's
// Anthropic account pool.
//
// The protocol half (frames, translation, streaming) lives in
// internal/pkg/cursor and knows nothing about accounts; this type is its only
// dependency: it picks an account with the session key as the sticky seed,
// translates the request onto that account's upstream, and hands back the SSE
// body. It also reports which account and model served the stream so the caller
// can bill the turn.
type CursorUpstream struct {
	gateway       *GatewayService
	groupID       *int64
	usedAccount   *Account
	upstreamModel string
}

// NewCursorUpstream builds the adapter for one request's group.
func NewCursorUpstream(gateway *GatewayService, groupID *int64) *CursorUpstream {
	return &CursorUpstream{gateway: gateway, groupID: groupID}
}

// UsedAccount reports the account that accepted the stream, or nil when none
// did. Callers must not use it before Stream returns.
func (u *CursorUpstream) UsedAccount() *Account { return u.usedAccount }

// UpstreamModel reports the model id actually sent upstream after mapping.
func (u *CursorUpstream) UpstreamModel() string { return u.upstreamModel }

// Stream implements cursor.Upstream.
//
// Failover happens here and only here: once this returns a body the gateway owns
// the stream, and switching accounts mid-stream would duplicate billing and
// splice two conversations together. Everything before the first byte is
// invisible to the client, so a dead account is simply swapped out.
func (u *CursorUpstream) Stream(ctx context.Context, req *cursor.AnthropicRequest, sessionKey string) (io.ReadCloser, error) {
	if u == nil || u.gateway == nil {
		return nil, &cursor.UpstreamError{Status: &cursor.Status{Code: 13, Message: "cursor upstream is not configured"}}
	}
	if req == nil {
		return nil, &cursor.UpstreamError{Status: &cursor.Status{Code: 3, Message: "empty request"}}
	}

	// One turn at a time per conversation. Cursor replays the whole history
	// every turn, so two concurrent turns of one conversation interleave their
	// streams and race on the same cache prefix.
	release, err := cursorSessionGate.acquire(ctx, sessionKey)
	if err != nil {
		return nil, &cursor.UpstreamError{
			Status: &cursor.Status{Code: 8, Message: "another turn is already running for this conversation"},
			Err:    err,
		}
	}
	body, err := u.streamLocked(ctx, req, sessionKey)
	if err != nil {
		release()
		return nil, err
	}
	return &gatedBody{ReadCloser: body, release: release}, nil
}

// streamLocked runs the account loop while the conversation lock is held.
func (u *CursorUpstream) streamLocked(ctx context.Context, req *cursor.AnthropicRequest, sessionKey string) (io.ReadCloser, error) {
	excluded := make(map[int64]struct{}, cursorMaxAccountAttempts)
	var lastErr error
	for attempt := 0; attempt < cursorMaxAccountAttempts; attempt++ {
		account, err := u.gateway.SelectAccountForModelWithExclusions(ctx, u.groupID, sessionKey, req.Model, excluded)
		if err != nil || account == nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, &cursor.UpstreamError{
				Status: &cursor.Status{Code: 14, Message: "no upstream account is available"},
				Err:    err,
			}
		}

		// A sticky binding can outlive the account's usability: an operator can
		// disable it, it can hit its quota, or a rate limit can land on it. The
		// sticky lookup returns the bound account without re-checking that, so
		// validate here, drop the binding and pick again instead of sending a
		// tenant's turn into an account that must not serve it.
		if !account.IsSchedulable() || shouldClearStickySession(account, req.Model) {
			u.clearSticky(ctx, sessionKey, account.ID)
			excluded[account.ID] = struct{}{}
			lastErr = &cursor.UpstreamError{
				Status: &cursor.Status{Code: 14, Message: "the pinned upstream account is no longer available"},
			}
			continue
		}

		body, retryable, attemptErr := u.attempt(ctx, account, req, sessionKey)
		if attemptErr == nil {
			return body, nil
		}
		lastErr = attemptErr
		excluded[account.ID] = struct{}{}
		logger.LegacyPrintf("service.cursor", "[cursor] attempt_failed account_id=%d attempt=%d retryable=%t error=%v",
			account.ID, attempt+1, retryable, attemptErr)
		if !retryable || ctx.Err() != nil {
			return nil, attemptErr
		}
	}
	return nil, lastErr
}

// clearSticky drops the conversation's binding when the account it points at
// can no longer serve it. A failure here is not fatal: the worst case is that
// the next turn rediscovers the same dead account and tries again.
func (u *CursorUpstream) clearSticky(ctx context.Context, sessionKey string, accountID int64) {
	if u == nil || u.gateway == nil || u.gateway.cache == nil || sessionKey == "" {
		return
	}
	_ = u.gateway.cache.DeleteSessionAccountID(ctx, derefGroupID(u.groupID), sessionKey)
	logger.LegacyPrintf("service.cursor", "[cursor] sticky_released reason=account_unschedulable account_id=%d session=%s",
		accountID, sessionKey)
}

// attempt runs the request against one account. The boolean reports whether a
// different account could plausibly succeed.
func (u *CursorUpstream) attempt(ctx context.Context, account *Account, req *cursor.AnthropicRequest, sessionKey string) (io.ReadCloser, bool, error) {
	// The account may map the public model name onto the provider's own id.
	upstreamModel := account.GetMappedModel(req.Model)
	translated := *req
	translated.Model = upstreamModel
	translated.Stream = true
	payload, err := json.Marshal(&translated)
	if err != nil {
		return nil, false, &cursor.UpstreamError{
			Status: &cursor.Status{Code: 13, Message: "could not encode the upstream request"},
			Err:    err,
		}
	}

	baseURL, err := u.gateway.validateUpstreamBaseURL(account.GetBaseURL())
	if err != nil {
		// A misconfigured base URL is an account-level problem: another account
		// may well be configured correctly.
		return nil, true, &cursor.UpstreamError{
			Status: &cursor.Status{Code: 14, Message: "upstream base url is not allowed"},
			Err:    err,
		}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, cursorAnthropicURL(baseURL), bytes.NewReader(payload))
	if err != nil {
		return nil, false, &cursor.UpstreamError{Status: &cursor.Status{Code: 13, Message: "invalid upstream request"}, Err: err}
	}
	httpReq.Header.Set("content-type", "application/json")
	httpReq.Header.Set("accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	// Betas never travel in the JSON body; they are a request header. Cursor
	// asks for them through model parameters (e.g. the 1M context variant).
	if len(translated.Betas) > 0 {
		httpReq.Header.Set("anthropic-beta", strings.Join(translated.Betas, ","))
	}
	if apiKey := strings.TrimSpace(account.GetCredential("api_key")); apiKey != "" {
		httpReq.Header.Set("x-api-key", apiKey)
	} else if token := strings.TrimSpace(account.GetCredential("access_token")); token != "" {
		httpReq.Header.Set("authorization", "Bearer "+token)
	} else {
		return nil, true, &cursor.UpstreamError{Status: &cursor.Status{Code: 16, Message: "upstream account has no credential"}}
	}

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	resp, err := u.gateway.httpUpstream.Do(httpReq, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		return nil, true, &cursor.UpstreamError{
			Status: &cursor.Status{Code: 14, Message: "upstream connection failed"},
			Err:    err,
		}
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		errorBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		_ = resp.Body.Close()
		message := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(errorBody)))
		if message == "" {
			message = fmt.Sprintf("upstream returned %d", resp.StatusCode)
		}
		retryable := u.gateway.shouldFailoverUpstreamError(resp.StatusCode)
		return nil, retryable, &cursor.UpstreamError{
			Status: &cursor.Status{Code: cursorStatusForHTTP(resp.StatusCode), Message: message},
		}
	}

	u.usedAccount = account
	u.upstreamModel = upstreamModel
	// Pin the conversation to this account only after the upstream accepted it:
	// binding a failed attempt would strand every later turn on a dead account.
	if sessionKey != "" {
		_ = u.gateway.BindStickySession(ctx, u.groupID, sessionKey, account.ID)
	}
	return resp.Body, false, nil
}

// cursorAnthropicURL builds the Messages endpoint for an account base URL.
// Accounts are configured both with and without the /v1 suffix, so the suffix
// is normalised rather than assumed.
func cursorAnthropicURL(baseURL string) string {
	trimmed := strings.TrimSuffix(strings.TrimSpace(baseURL), "/")
	trimmed = strings.TrimSuffix(trimmed, "/v1")
	return trimmed + "/v1/messages"
}

// cursorStatusForHTTP maps an upstream HTTP status onto the google.rpc code the
// Cursor client understands.
func cursorStatusForHTTP(status int) int {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusRequestEntityTooLarge:
		return 3 // invalid_argument
	case http.StatusUnauthorized:
		return 16 // unauthenticated
	case http.StatusForbidden:
		return 7 // permission_denied
	case http.StatusNotFound:
		return 5 // not_found
	case http.StatusTooManyRequests:
		return 8 // resource_exhausted
	case http.StatusGatewayTimeout:
		return 4 // deadline_exceeded
	case http.StatusServiceUnavailable:
		return 14 // unavailable
	default:
		return 13 // internal
	}
}
