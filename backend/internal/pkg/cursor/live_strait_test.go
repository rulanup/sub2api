//go:build live

package cursor

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Live end-to-end check of the Cursor endpoint against a real
// Anthropic-compatible provider. Enable with:
//
//	STRAIT_KEY=sk-... go test -tags live ./internal/pkg/cursor -run TestLive -v
//
// It exercises the whole protocol server (runReady -> frames -> invocationEnd),
// the request translation, the SSE parser and the usage accounting. It costs a
// few thousand tokens per run, so it never runs in CI.

type liveUpstream struct {
	baseURL string
	apiKey  string
	model   string
	calls   int
}

func (u *liveUpstream) Stream(ctx context.Context, req *AnthropicRequest, sessionKey string) (io.ReadCloser, error) {
	u.calls++
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("content-type", "application/json")
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	httpReq.Header.Set("x-api-key", u.apiKey)
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		return nil, &UpstreamError{Status: &Status{Code: 3, Message: string(detail)}}
	}
	return resp.Body, nil
}

func liveEnv(t *testing.T) (baseURL, apiKey string) {
	t.Helper()
	apiKey = strings.TrimSpace(os.Getenv("STRAIT_KEY"))
	if apiKey == "" {
		t.Skip("STRAIT_KEY is not set")
	}
	baseURL = strings.TrimSpace(os.Getenv("STRAIT_BASE"))
	if baseURL == "" {
		baseURL = "https://straitapi.com"
	}
	return baseURL, apiKey
}

// longSystemPrompt gives the cache enough prefix to be worth caching (Anthropic
// only caches a minimum number of tokens).
func longSystemPrompt() string {
	var builder strings.Builder
	builder.WriteString("You are a coding assistant. Answer tersely.\n\nReference notes:\n")
	for builder.Len() < 12000 {
		builder.WriteString("- The gateway replays the full history each turn, so the prompt prefix stays byte-identical across turns.\n")
	}
	return builder.String()
}

func startLiveServer(t *testing.T, upstream *liveUpstream) (*httptest.Server, *[]Completion) {
	t.Helper()
	completions := &[]Completion{}
	server := &Server{Upstream: upstream}
	server.OnComplete = func(result Completion) {
		*completions = append(*completions, result)
	}
	return newH2CServer(t, server), completions
}

// sendTurn performs one RunInference exchange and returns the frames.
func sendTurn(t *testing.T, client *http.Client, url string, invocation *InvocationRequest, model string, tools []Tool, thinking bool) []Frame {
	t.Helper()
	var body bytes.Buffer
	parameters := []ModelParameter{}
	if thinking {
		parameters = append(parameters, ModelParameter{ID: "thinking", Value: "true"})
	}
	run, err := EncodeJSONFrame(map[string]any{
		"runRequest": map[string]any{
			"conversationId": "live-conv",
			"requestedModel": map[string]any{"modelId": model, "parameters": parameters},
			"agentMode":      "agent",
		},
	})
	require.NoError(t, err)
	invoke, err := EncodeJSONFrame(map[string]any{
		"invokeModel": map[string]any{"invocationId": "live-inv", "request": map[string]any{
			"messages":    invocation.Messages,
			"tools":       tools,
			"modelConfig": map[string]any{"maxTokens": 256},
		}},
	})
	require.NoError(t, err)
	_, _ = body.Write(run)
	_, _ = body.Write(invoke)

	req, err := http.NewRequest(http.MethodPost, url+RunRequestPath, &body)
	require.NoError(t, err)
	req.Header.Set("content-type", ContentTypeConnectJSON)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	return readAllFrames(t, resp.Body)
}

func frameText(frames []Frame) string {
	var builder strings.Builder
	for _, frame := range frames {
		if len(frame.Payload) == 0 {
			continue
		}
		var envelope struct {
			InvocationResponse struct {
				Response struct {
					TextPart struct {
						Text string `json:"text"`
					} `json:"textPart"`
				} `json:"response"`
			} `json:"invocationResponse"`
		}
		if json.Unmarshal(frame.Payload, &envelope) == nil {
			builder.WriteString(envelope.InvocationResponse.Response.TextPart.Text)
		}
	}
	return builder.String()
}

func TestLiveTextAndCacheAcrossTurns(t *testing.T) {
	baseURL, apiKey := liveEnv(t)
	upstream := &liveUpstream{baseURL: baseURL, apiKey: apiKey}
	srv, completions := startLiveServer(t, upstream)
	client := h2cClient()

	system := Message{Role: RoleSystem, Text: strPtr(longSystemPrompt())}
	firstUser := Message{Role: RoleUser, Text: strPtr("Reply with exactly: ok")}

	turn1 := &InvocationRequest{Messages: []Message{system, firstUser}}
	started := time.Now()
	frames1 := sendTurn(t, client, srv.URL, turn1, "claude-haiku-5-5", nil, false)
	firstToken := time.Since(started)
	text1 := strings.TrimSpace(frameText(frames1))
	t.Logf("turn 1: %.2fs to full response, %d frames, text=%q", firstToken.Seconds(), len(frames1), text1)
	if text1 == "" {
		for i, frame := range frames1 {
			t.Logf("frame %d: %s", i, string(frame.Payload))
		}
	}
	require.NotEmpty(t, text1, "the provider must return assistant text")
	require.True(t, frames1[len(frames1)-1].IsEnd(), "the stream must end with a Connect END frame")
	require.Len(t, *completions, 1)
	require.Greater(t, (*completions)[0].InputTokens, 0, "usage must be reported")

	// Turn 2 repeats the same prefix and adds one exchange: the cache must hit.
	secondUser := Message{Role: RoleUser, Text: strPtr("Again: ok")}
	turn2 := &InvocationRequest{Messages: []Message{
		system, firstUser, {Role: RoleAssistant, Text: strPtr(text1)}, secondUser,
	}}
	frames2 := sendTurn(t, client, srv.URL, turn2, "claude-haiku-5-5", nil, false)
	require.NotEmpty(t, strings.TrimSpace(frameText(frames2)))
	require.Len(t, *completions, 2)

	t.Logf("turn 2 usage: input=%d cacheRead=%d cacheWrite=%d",
		(*completions)[1].InputTokens, (*completions)[1].CacheReadTokens, (*completions)[1].CacheWriteTokens)
	require.Greater(t, (*completions)[1].CacheReadTokens, 0, "the replayed prefix must be served from cache")
}

func TestLiveToolCallRoundTrip(t *testing.T) {
	baseURL, apiKey := liveEnv(t)
	upstream := &liveUpstream{baseURL: baseURL, apiKey: apiKey}
	srv, _ := startLiveServer(t, upstream)
	client := h2cClient()

	tools := []Tool{{
		Name:        "get_time",
		Description: "Return the current time in UTC. Call this whenever the user asks for the time.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"zone":{"type":"string"}},"required":[]}`),
	}}
	invocation := &InvocationRequest{Messages: []Message{
		{Role: RoleUser, Text: strPtr("What time is it? Use the get_time tool.")},
	}}

	frames := sendTurn(t, client, srv.URL, invocation, "claude-haiku-5-5", tools, false)

	var sawCompleteToolCall bool
	for _, frame := range frames {
		if len(frame.Payload) == 0 {
			continue
		}
		payload := string(frame.Payload)
		if strings.Contains(payload, `"toolCallPart"`) && strings.Contains(payload, `"isComplete":true`) {
			require.Contains(t, payload, `"toolName":"get_time"`)
			sawCompleteToolCall = true
		}
	}
	require.True(t, sawCompleteToolCall, "a complete toolCallPart frame must reach the client")
}
