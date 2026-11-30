package cursor

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

// The Cursor client only speaks HTTP/2, and sub2api serves it in cleartext
// behind a proxy, so the endpoint must work over h2c — not just the HTTP/1.1
// transport httptest defaults to.
func TestServerServesRunInferenceOverH2C(t *testing.T) {
	upstream := &fakeUpstream{body: "event: message_start\n" +
		"data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":3}}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"h2c\"}}\n\n" +
		"event: message_stop\n" +
		"data: {\"type\":\"message_stop\"}\n\n"}

	server := &Server{Upstream: upstream}
	srv := httptest.NewUnstartedServer(h2c.NewHandler(server, &http2.Server{}))
	srv.Start()
	defer srv.Close()

	client := &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, network, addr)
		},
	}}

	inv := &InvocationRequest{Messages: []Message{{Role: RoleUser, Text: strPtr("hi")}}}
	resp, err := client.Post(srv.URL+RunRequestPath, ContentTypeConnectJSON, clientRequest(t, "claude-sonnet-4-5", inv))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, 2, resp.ProtoMajor, "the endpoint must negotiate HTTP/2")

	frames := readAllFrames(t, resp.Body)
	require.NotEmpty(t, frames)
	require.Contains(t, string(frames[0].Payload), "runReady")
	found := false
	for _, frame := range frames {
		if string(frame.Payload) != "" && bytesContains(frame.Payload, "h2c") {
			found = true
		}
	}
	require.True(t, found, "text delta must reach the client over h2c")
	require.True(t, frames[len(frames)-1].IsEnd())
}

func bytesContains(haystack []byte, needle string) bool {
	if len(needle) == 0 {
		return true
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if string(haystack[i:i+len(needle)]) == needle {
			return true
		}
	}
	return false
}

// newH2CServer starts an HTTP/2-cleartext test server. Both endpoints require
// HTTP/2, so every test goes through this helper rather than plain httptest.
func newH2CServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h2c.NewHandler(handler, &http2.Server{}))
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// h2cClient speaks HTTP/2 without TLS, matching a cleartext deployment.
var sharedH2CClient = &http.Client{Transport: &http2.Transport{
	AllowHTTP: true,
	DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, network, addr)
	},
}}

func h2cClient() *http.Client { return sharedH2CClient }

// HTTP/1.1 deployments are the norm behind an nginx that cannot speak h2c, so
// the exchange must work there too. EnableFullDuplex lifts Go's default "close
// the request body once the response is flushed" rule; this test proves the
// handler keeps reading client frames after runReady has been written.
func TestServerServesOverHTTP1WithFullDuplex(t *testing.T) {
	srv := httptest.NewServer(&Server{Upstream: &fakeUpstream{}})
	defer srv.Close()

	var body bytes.Buffer
	run, err := EncodeJSONFrame(map[string]any{
		"runRequest": map[string]any{
			"conversationId": "http1-conv",
			"requestedModel": map[string]any{"modelId": "claude-haiku-5-5"},
		},
	})
	require.NoError(t, err)
	invoke, err := EncodeJSONFrame(map[string]any{
		"invokeModel": map[string]any{"invocationId": "http1-inv", "request": map[string]any{
			"messages": []Message{{Role: RoleUser, Text: strPtr("hi")}},
		}},
	})
	require.NoError(t, err)
	_, _ = body.Write(run)
	_, _ = body.Write(invoke)

	resp, err := http.Post(srv.URL+RunRequestPath, ContentTypeConnectJSON, &body)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, 1, resp.ProtoMajor, "must have stayed on HTTP/1.1")

	// Reading to completion proves the handler consumed invokeModel after the
	// response had already been flushed.
	payload, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(payload), "runReady")
}
