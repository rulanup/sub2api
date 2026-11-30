package cursor

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSSEParserHandlesSplitChunks(t *testing.T) {
	stream := "event: message_start\n" +
		"data: {\"type\":\"message_start\"}\n" +
		"\n" +
		": keep-alive\n" +
		"\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\"}\n" +
		"\n"

	for _, chunkSize := range []int{1, 3, 7, len(stream)} {
		var events []string
		parser := &SSEParser{}
		emit := func(event, data []byte) error {
			events = append(events, string(event)+"|"+string(data))
			return nil
		}
		for i := 0; i < len(stream); i += chunkSize {
			end := i + chunkSize
			if end > len(stream) {
				end = len(stream)
			}
			require.NoError(t, parser.Feed([]byte(stream[i:end]), emit))
		}
		require.NoError(t, parser.Close(emit))
		require.Len(t, events, 2, "chunk size %d", chunkSize)
		require.Equal(t, `message_start|{"type":"message_start"}`, events[0])
		require.Equal(t, `content_block_delta|{"type":"content_block_delta"}`, events[1])
	}
}

func TestSSEParserJoinsMultipleDataLines(t *testing.T) {
	parser := &SSEParser{}
	var got string
	emit := func(event, data []byte) error {
		got = string(data)
		return nil
	}
	require.NoError(t, parser.Feed([]byte("event: x\ndata: one\ndata: two\n\n"), emit))
	require.Equal(t, "one\ntwo", got)
}

type frameRun struct {
	envelopes  []map[string]json.RawMessage
	endFrames  int
	translator *StreamTranslator
}

// runStream feeds the raw bytes through the parser and translator, decoding
// every emitted frame. Empty end frames are counted separately because they
// carry no JSON.
func runStream(t *testing.T, chunks [][]byte) frameRun {
	t.Helper()
	run := frameRun{translator: NewStreamTranslator("inv-1")}
	parser := &SSEParser{}
	emitFrame := func(frame []byte) error {
		decoder := NewFrameDecoder()
		frames, err := decoder.Push(frame)
		require.NoError(t, err)
		require.Len(t, frames, 1)
		if frames[0].IsEnd() {
			run.endFrames++
			require.Empty(t, frames[0].Payload)
			return nil
		}
		var envelope map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(frames[0].Payload, &envelope))
		run.envelopes = append(run.envelopes, envelope)
		return nil
	}
	emitEvent := func(event, data []byte) error {
		return run.translator.Handle(event, data, emitFrame)
	}
	for _, chunk := range chunks {
		require.NoError(t, parser.Feed(chunk, emitEvent))
	}
	require.NoError(t, parser.Close(emitEvent))
	return run
}

func TestTranslatorStreamsTextAndUsage(t *testing.T) {
	stream := "event: message_start\n" +
		"data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":100,\"cache_read_input_tokens\":60,\"cache_creation_input_tokens\":5}}}\n\n" +
		"event: content_block_start\n" +
		"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\"}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hel\"}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"lo \\\"world\\\"\"}}\n\n" +
		"event: content_block_stop\n" +
		"data: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_delta\n" +
		"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":7},\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n" +
		"event: message_stop\n" +
		"data: {\"type\":\"message_stop\"}\n\n"

	run := runStream(t, [][]byte{[]byte(stream)})
	require.True(t, run.translator.Ended())
	require.Equal(t, 1, run.endFrames)
	require.Len(t, run.envelopes, 4) // two text deltas, usage, invocationEnd

	require.Contains(t, string(run.envelopes[0]["invocationResponse"]), `"Hel"`)
	require.Contains(t, string(run.envelopes[1]["invocationResponse"]), `lo \"world\"`)
	// Anthropic's input_tokens excludes the cache, so Cursor's inclusive
	// promptTokens is 100 input + 60 read + 5 write.
	require.Contains(t, string(run.envelopes[2]["invocationResponse"]), `"promptTokens":165`)
	require.Contains(t, string(run.envelopes[2]["invocationResponse"]), `"completionTokens":7`)
	require.Contains(t, run.envelopes[3], "invocationEnd")
	require.NotContains(t, string(run.envelopes[3]["invocationEnd"]), "error")

	input, output, read, write := run.translator.Usage()
	require.Equal(t, 100, input, "billing keeps Anthropic's exclusive input")
	require.Equal(t, 7, output)
	require.Equal(t, 60, read)
	require.Equal(t, 5, write)
}

func TestTranslatorEmitsCompleteToolCall(t *testing.T) {
	stream := "event: content_block_start\n" +
		"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"call-1\",\"name\":\"Bash\"}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"command\\\":\"}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"ls\\\"}\"}}\n\n" +
		"event: content_block_stop\n" +
		"data: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_stop\n" +
		"data: {\"type\":\"message_stop\"}\n\n"

	run := runStream(t, [][]byte{[]byte(stream)})
	require.Equal(t, 1, run.endFrames)
	require.Len(t, run.envelopes, 2) // complete tool call, invocationEnd

	toolFrame := string(run.envelopes[0]["invocationResponse"])
	require.Contains(t, toolFrame, `"toolCallId":"call-1"`)
	require.Contains(t, toolFrame, `"toolName":"Bash"`)
	require.Contains(t, toolFrame, `"isComplete":true`)
	require.Contains(t, toolFrame, `\"command\":\"ls\"`)
}

func TestTranslatorPassesThroughThinking(t *testing.T) {
	stream := "event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"hmm\"}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"signature_delta\",\"signature\":\"sig-abc\"}}\n\n" +
		"event: message_stop\n" +
		"data: {\"type\":\"message_stop\"}\n\n"

	run := runStream(t, [][]byte{[]byte(stream)})
	require.Len(t, run.envelopes, 3)
	require.Contains(t, string(run.envelopes[0]["invocationResponse"]), `"thinkingPart":{"text":"hmm"}`)
	require.Contains(t, string(run.envelopes[1]["invocationResponse"]), `"signature":"sig-abc","isFinal":true`)
}

func TestTranslatorReportsUpstreamError(t *testing.T) {
	stream := "event: error\n" +
		"data: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n"

	translator := NewStreamTranslator("inv-1")
	parser := &SSEParser{}
	var frames [][]byte
	emitFrame := func(frame []byte) error {
		frames = append(frames, append([]byte(nil), frame...))
		return nil
	}
	err := parser.Feed([]byte(stream), func(event, data []byte) error {
		return translator.Handle(event, data, emitFrame)
	})
	require.ErrorIs(t, err, ErrUpstreamStream)
	require.True(t, translator.Ended())
	require.NotEmpty(t, frames)

	end := payloadOf(t, frames[len(frames)-2])
	require.Contains(t, string(end), "invocationEnd")
	require.Contains(t, string(end), `"code":14`)
	require.Contains(t, string(end), "Overloaded")
}

func TestTranslatorFinishRejectsTruncatedStream(t *testing.T) {
	translator := NewStreamTranslator("inv-1")
	var frames [][]byte
	emit := func(frame []byte) error {
		frames = append(frames, append([]byte(nil), frame...))
		return nil
	}
	require.ErrorIs(t, translator.Finish(emit), ErrUpstreamStream)
	require.True(t, translator.Ended())
	require.NotEmpty(t, frames)
	require.Contains(t, string(payloadOf(t, frames[0])), "invocationEnd")
	require.Contains(t, string(payloadOf(t, frames[0])), `"code":14`)
}

func BenchmarkTranslatorTextDelta(b *testing.B) {
	translator := NewStreamTranslator("inv-1")
	data := []byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a token of text"}}`)
	emit := func([]byte) error { return nil }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := translator.Handle(nil, data, emit); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSSEParserFeed(b *testing.B) {
	stream := []byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n")
	parser := &SSEParser{}
	emit := func(event, data []byte) error { return nil }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := parser.Feed(stream, emit); err != nil {
			b.Fatal(err)
		}
	}
}

func TestTranslatorTextDeltaHandlesEscapes(t *testing.T) {
	cases := []string{
		"plain text",
		`quote "here"`,
		`back\\slash`,
		"new\nline\ttab",
		"unicode 中文 😀",
		"control \u0001 char",
	}
	for _, text := range cases {
		payload, err := json.Marshal(map[string]any{
			"type":  "content_block_delta",
			"index": 0,
			"delta": map[string]any{"type": "text_delta", "text": text},
		})
		require.NoError(t, err)

		translator := NewStreamTranslator("inv-1")
		var frames [][]byte
		emit := func(frame []byte) error {
			frames = append(frames, append([]byte(nil), frame...))
			return nil
		}
		require.NoError(t, translator.Handle(nil, payload, emit))
		require.Len(t, frames, 1, "text %q", text)

		var envelope struct {
			InvocationResponse struct {
				Response struct {
					TextPart struct {
						Text string `json:"text"`
					} `json:"textPart"`
				} `json:"response"`
			} `json:"invocationResponse"`
		}
		require.NoError(t, json.Unmarshal(payloadOf(t, frames[0]), &envelope))
		require.Equal(t, text, envelope.InvocationResponse.Response.TextPart.Text)
	}
}

func TestScanTopLevelFieldSkipsNestedValues(t *testing.T) {
	data := []byte(`{"a":{"text":"nested"},"text":"outer","b":[1,{"c":2}]}`)
	value, ok := scanTopLevelField(data, "text")
	require.True(t, ok)
	require.Equal(t, `"outer"`, string(value))

	_, ok = scanTopLevelField(data, "missing")
	require.False(t, ok)

	_, ok = scanTopLevelField([]byte("not an object"), "text")
	require.False(t, ok)
}
