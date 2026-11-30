package cursor

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// trickyStrings cover the JSON escaping paths the hand-rolled writer must match.
var trickyStrings = []string{
	"",
	"plain text",
	`quotes "inside"`,
	`backslash \\ inside`,
	"line\nbreak\rand\ttab",
	"control \x01\x1f chars",
	"unicode 中文 😀",
}

func payloadOf(t *testing.T, frame []byte) []byte {
	t.Helper()
	decoder := NewFrameDecoder()
	frames, err := decoder.Push(frame)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	return frames[0].Payload
}

func TestAppendTextFrameMatchesMarshaledShape(t *testing.T) {
	for _, text := range trickyStrings {
		t.Run("text", func(t *testing.T) {
			frame := AppendTextFrame(nil, "inv-1", text)
			got := payloadOf(t, frame)

			reference, err := json.Marshal(map[string]any{
				"invocationResponse": map[string]any{
					"invocationId": "inv-1",
					"response":     map[string]any{"textPart": map[string]any{"text": text}},
				},
			})
			require.NoError(t, err)
			require.JSONEq(t, string(reference), string(got))
		})
	}
}

func TestAppendThinkingFrameShapes(t *testing.T) {
	frame := AppendThinkingFrame(nil, "inv-1", "hmm", "sig==", true)
	got := payloadOf(t, frame)
	require.JSONEq(t, `{"invocationResponse":{"invocationId":"inv-1","response":{"thinkingPart":{"text":"hmm","signature":"sig==","isFinal":true}}}}`, string(got))

	frame = AppendThinkingFrame(nil, "inv-1", "hmm", "", false)
	require.JSONEq(t, `{"invocationResponse":{"invocationId":"inv-1","response":{"thinkingPart":{"text":"hmm"}}}}`, string(payloadOf(t, frame)))
}

func TestAppendToolCallFrameShapes(t *testing.T) {
	frame := AppendToolCallFrame(nil, "inv-1", "call-1", "Bash", `{"command":"ls"}`, true)
	got := payloadOf(t, frame)
	require.JSONEq(t, `{"invocationResponse":{"invocationId":"inv-1","response":{"toolCallPart":{"toolCallId":"call-1","toolName":"Bash","args":"{\"command\":\"ls\"}","isComplete":true}}}}`, string(got))

	// An incomplete fragment omits isComplete so the client keeps buffering.
	frame = AppendToolCallFrame(nil, "inv-1", "call-1", "Bash", "", false)
	require.JSONEq(t, `{"invocationResponse":{"invocationId":"inv-1","response":{"toolCallPart":{"toolCallId":"call-1","toolName":"Bash"}}}}`, string(payloadOf(t, frame)))
}

func TestAppendUsageFrameShapes(t *testing.T) {
	frame := AppendUsageFrame(nil, "inv-1", &StreamUsage{
		PromptTokens: 100, CompletionTokens: 20, CacheReadTokens: 60, CacheWriteTokens: 5,
	})
	require.JSONEq(t,
		`{"invocationResponse":{"invocationId":"inv-1","response":{"usage":{"promptTokens":100,"completionTokens":20,"cacheReadTokens":60,"cacheWriteTokens":5}}}}`,
		string(payloadOf(t, frame)))

	// Zero cache counters are omitted rather than sent as zeros.
	frame = AppendUsageFrame(nil, "inv-1", &StreamUsage{PromptTokens: 1, CompletionTokens: 2})
	require.JSONEq(t,
		`{"invocationResponse":{"invocationId":"inv-1","response":{"usage":{"promptTokens":1,"completionTokens":2}}}}`,
		string(payloadOf(t, frame)))
}

func TestAppendRunReadyFrame(t *testing.T) {
	frame := AppendRunReadyFrame(nil, "claude-sonnet-4-5")
	require.JSONEq(t,
		`{"runReady":{"resolvedModel":{"modelId":"claude-sonnet-4-5"}}}`,
		string(payloadOf(t, frame)))
}

func TestAppendInvocationEndFrame(t *testing.T) {
	require.JSONEq(t, `{"invocationEnd":{"invocationId":"inv-1"}}`,
		string(payloadOf(t, AppendInvocationEndFrame(nil, "inv-1", nil))))

	frame := AppendInvocationEndFrame(nil, "inv-1", &Status{Code: 8, Message: `quota "exhausted"`})
	require.JSONEq(t,
		`{"invocationEnd":{"invocationId":"inv-1","error":{"code":8,"message":"quota \"exhausted\""}}}`,
		string(payloadOf(t, frame)))
}

func TestAppendStreamEndFrame(t *testing.T) {
	frame := AppendStreamEndFrame(nil, nil)
	decoder := NewFrameDecoder()
	frames, err := decoder.Push(frame)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.True(t, frames[0].IsEnd())
	require.Empty(t, frames[0].Payload)

	withError := AppendStreamEndFrame(nil, &Status{Code: 8, Message: "slow down"})
	parsed, err := ParseConnectError(payloadOf(t, withError))
	require.NoError(t, err)
	require.Equal(t, 429, parsed.Status)
}

func TestAppendFrameReusesBuffer(t *testing.T) {
	buffer := make([]byte, 0, 4096)
	first := AppendTextFrame(buffer, "inv-1", "hello")
	firstLen := len(first)
	second := AppendTextFrame(first[:0], "inv-2", "world")
	require.Equal(t, firstLen, len(second), "same shape, same length")
	require.Contains(t, string(second), "inv-2")
}

func BenchmarkAppendTextFrame(b *testing.B) {
	buffer := make([]byte, 0, 4096)
	text := "the quick brown fox jumps over the lazy dog"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buffer = AppendTextFrame(buffer[:0], "inv-1234", text)
	}
	_ = buffer
}

func BenchmarkAppendTextFrameEscaped(b *testing.B) {
	buffer := make([]byte, 0, 4096)
	text := "path\\to\\file with \"quotes\" and\nnewlines"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buffer = AppendTextFrame(buffer[:0], "inv-1234", text)
	}
	_ = buffer
}
