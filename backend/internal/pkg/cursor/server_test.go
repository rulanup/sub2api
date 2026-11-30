package cursor

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeUpstream struct {
	body       string
	err        error
	gotRequest *AnthropicRequest
	gotSession string
}

func (f *fakeUpstream) Stream(ctx context.Context, req *AnthropicRequest, sessionKey string) (io.ReadCloser, error) {
	f.gotRequest = req
	f.gotSession = sessionKey
	if f.err != nil {
		return nil, f.err
	}
	return io.NopCloser(strings.NewReader(f.body)), nil
}

func clientRequest(t *testing.T, model string, inv *InvocationRequest) *bytes.Buffer {
	t.Helper()
	var body bytes.Buffer
	run, err := EncodeJSONFrame(map[string]any{
		"runRequest": map[string]any{
			"conversationId": "conv-1",
			"requestedModel": map[string]any{"modelId": model},
			"agentMode":      "agent",
		},
	})
	require.NoError(t, err)
	invoke, err := EncodeJSONFrame(map[string]any{
		"invokeModel": map[string]any{"invocationId": "inv-1", "request": inv},
	})
	require.NoError(t, err)
	_, _ = body.Write(run)
	_, _ = body.Write(invoke)
	return &body
}

func readAllFrames(t *testing.T, body io.Reader) []Frame {
	t.Helper()
	decoder := NewFrameDecoder()
	var frames []Frame
	chunk := make([]byte, 4096)
	for {
		n, err := body.Read(chunk)
		if n > 0 {
			got, pushErr := decoder.Push(chunk[:n])
			require.NoError(t, pushErr)
			frames = append(frames, got...)
		}
		if err != nil {
			break
		}
	}
	return frames
}

func TestServerStreamsFullExchange(t *testing.T) {
	upstream := &fakeUpstream{body: "event: message_start\n" +
		"data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":12,\"cache_read_input_tokens\":0}}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello\"}}\n\n" +
		"event: message_delta\n" +
		"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":3}}\n\n" +
		"event: message_stop\n" +
		"data: {\"type\":\"message_stop\"}\n\n"}

	srv := newH2CServer(t, &Server{Upstream: upstream})
	defer srv.Close()

	inv := &InvocationRequest{Messages: []Message{
		{Role: RoleSystem, Text: strPtr("sys")},
		{Role: RoleUser, Text: strPtr("hi")},
	}}
	resp, err := h2cClient().Post(srv.URL+RunRequestPath, ContentTypeConnectJSON, clientRequest(t, "claude-sonnet-4-5", inv))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, ContentTypeConnectJSON, resp.Header.Get("content-type"))

	frames := readAllFrames(t, resp.Body)
	require.GreaterOrEqual(t, len(frames), 4)

	require.Contains(t, string(frames[0].Payload), "runReady")
	require.Contains(t, string(frames[0].Payload), "claude-sonnet-4-5")

	require.Contains(t, string(frames[1].Payload), `"hello"`)

	require.Contains(t, string(frames[len(frames)-2].Payload), "invocationEnd")
	require.Contains(t, string(frames[len(frames)-2].Payload), "inv-1")
	require.True(t, frames[len(frames)-1].IsEnd())

	// The upstream receives the translated request and the sticky key.
	require.NotNil(t, upstream.gotRequest)
	require.Equal(t, "claude-sonnet-4-5", upstream.gotRequest.Model)
	require.Len(t, upstream.gotRequest.Messages, 1)
	require.Contains(t, upstream.gotSession, StickyNamespace+"content:", "no header means a content-derived key")
}

func TestServerRejectsInvokeBeforeRun(t *testing.T) {
	srv := newH2CServer(t, &Server{Upstream: &fakeUpstream{}})
	defer srv.Close()

	var body bytes.Buffer
	invoke, err := EncodeJSONFrame(map[string]any{
		"invokeModel": map[string]any{"invocationId": "inv-1", "request": map[string]any{}},
	})
	require.NoError(t, err)
	_, _ = body.Write(invoke)

	resp, err := h2cClient().Post(srv.URL+RunRequestPath, ContentTypeConnectJSON, &body)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	frames := readAllFrames(t, resp.Body)
	require.NotEmpty(t, frames)
	require.Contains(t, string(frames[0].Payload), `"code":3`)
	require.True(t, frames[len(frames)-1].IsEnd())
}

func TestServerReportsUpstreamError(t *testing.T) {
	upstream := &fakeUpstream{err: &UpstreamError{
		Status: &Status{Code: 8, Message: "quota exhausted"},
		Err:    io.EOF,
	}}
	srv := newH2CServer(t, &Server{Upstream: upstream})
	defer srv.Close()

	inv := &InvocationRequest{Messages: []Message{{Role: RoleUser, Text: strPtr("hi")}}}
	resp, err := h2cClient().Post(srv.URL+RunRequestPath, ContentTypeConnectJSON, clientRequest(t, "m", inv))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	frames := readAllFrames(t, resp.Body)
	require.NotEmpty(t, frames)
	last := string(frames[len(frames)-2].Payload)
	require.Contains(t, last, "invocationEnd")
	require.Contains(t, last, `"code":8`)
	require.Contains(t, last, "quota exhausted")
	require.True(t, frames[len(frames)-1].IsEnd())
}

func TestServerRejectsEmptyPrompt(t *testing.T) {
	srv := newH2CServer(t, &Server{Upstream: &fakeUpstream{}})
	defer srv.Close()

	inv := &InvocationRequest{Messages: []Message{{Role: RoleSystem, Text: strPtr("only system")}}}
	resp, err := h2cClient().Post(srv.URL+RunRequestPath, ContentTypeConnectJSON, clientRequest(t, "m", inv))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	frames := readAllFrames(t, resp.Body)
	require.Contains(t, string(frames[len(frames)-2].Payload), `"code":3`)
}

func TestServerRejectsGet(t *testing.T) {
	srv := newH2CServer(t, &Server{Upstream: &fakeUpstream{}})
	defer srv.Close()

	resp, err := h2cClient().Get(srv.URL + RunRequestPath)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
}

func TestServeStreamSingleShot(t *testing.T) {
	upstream := &fakeUpstream{body: "event: message_start\n" +
		"data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":5}}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"yo\"}}\n\n" +
		"event: message_stop\n" +
		"data: {\"type\":\"message_stop\"}\n\n"}

	srv := newH2CServer(t, &Server{Upstream: upstream})
	defer srv.Close()

	request, err := EncodeJSONFrame(map[string]any{
		"messages":       []map[string]any{{"role": RoleUser, "text": "hi"}},
		"requestedModel": map[string]any{"modelId": "claude-sonnet-4-5"},
		"modelId":        "claude-sonnet-4-5",
		"conversationId": "conv-1",
		"invocationId":   "inv-9",
	})
	require.NoError(t, err)

	resp, err := h2cClient().Post(srv.URL+StreamPath, ContentTypeConnectJSON, bytes.NewReader(request))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	frames := readAllFrames(t, resp.Body)
	require.GreaterOrEqual(t, len(frames), 2)
	require.Contains(t, string(frames[0].Payload), `"yo"`)

	last := frames[len(frames)-1]
	require.True(t, last.IsEnd())
	for _, frame := range frames {
		require.NotContains(t, string(frame.Payload), "invocationEnd", "/Stream has no invocationEnd envelope")
	}
}

func TestServeStreamRejectsEmptyPrompt(t *testing.T) {
	srv := newH2CServer(t, &Server{Upstream: &fakeUpstream{}})
	defer srv.Close()

	request, err := EncodeJSONFrame(map[string]any{
		"messages":       []map[string]any{{"role": RoleSystem, "text": "only system"}},
		"requestedModel": map[string]any{"modelId": "m"},
		"invocationId":   "inv-9",
	})
	require.NoError(t, err)

	resp, err := h2cClient().Post(srv.URL+StreamPath, ContentTypeConnectJSON, bytes.NewReader(request))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	frames := readAllFrames(t, resp.Body)
	require.NotEmpty(t, frames)
	require.True(t, frames[len(frames)-1].IsEnd())
}

func TestServerRejectsModelOutsideAllowlist(t *testing.T) {
	upstream := &fakeUpstream{body: "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"}
	server := &Server{
		Upstream: upstream,
		ValidateModel: func(model string) *Status {
			if model == "allowed-model" {
				return nil
			}
			return &Status{Code: 5, Message: "model not allowed"}
		},
	}
	srv := newH2CServer(t, server)
	defer srv.Close()

	inv := &InvocationRequest{Messages: []Message{{Role: RoleUser, Text: strPtr("hi")}}}
	resp, err := h2cClient().Post(srv.URL+RunRequestPath, ContentTypeConnectJSON, clientRequest(t, "forbidden-model", inv))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	frames := readAllFrames(t, resp.Body)
	require.NotEmpty(t, frames)
	require.Contains(t, string(frames[0].Payload), `"code":5`)
	require.Nil(t, upstream.gotRequest, "a rejected model must never reach the upstream")
	require.True(t, frames[len(frames)-1].IsEnd())
}
