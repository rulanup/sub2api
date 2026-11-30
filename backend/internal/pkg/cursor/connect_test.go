package cursor

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEncodeFrameRoundTrip(t *testing.T) {
	payload := []byte(`{"runRequest":{"conversationId":"c1"}}`)
	encoded := EncodeFrame(payload, 0)

	decoder := NewFrameDecoder()
	frames, err := decoder.Push(encoded)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.Equal(t, uint8(0), frames[0].Flags)
	require.Equal(t, payload, frames[0].Payload)
	require.NoError(t, decoder.Finish())
}

func TestFrameDecoderHandlesSplitChunks(t *testing.T) {
	first := EncodeFrame([]byte("hello"), 0)
	second := EncodeFrame([]byte("world"), 0)
	stream := append(append([]byte{}, first...), second...)

	decoder := NewFrameDecoder()
	// Feed one byte at a time. The first envelope is 5+5 bytes, so nothing may
	// surface before its final byte, and the second may surface on its own.
	var collected []Frame
	for i := 0; i < len(stream); i++ {
		frames, err := decoder.Push(stream[i : i+1])
		require.NoError(t, err)
		if i < len(first)-1 {
			require.Empty(t, frames, "frame completed early at byte %d", i)
		}
		collected = append(collected, frames...)
	}
	require.Len(t, collected, 2)
	require.Equal(t, []byte("hello"), collected[0].Payload)
	require.Equal(t, []byte("world"), collected[1].Payload)
}

func TestFrameDecoderRejectsOversizedPayload(t *testing.T) {
	header := EncodeFrame(nil, 0)
	// Claim a payload far beyond the ceiling without sending it.
	header[1] = 0xFF
	header[2] = 0xFF
	header[3] = 0xFF
	header[4] = 0xFF

	decoder := NewFrameDecoder()
	_, err := decoder.Push(header)
	require.Error(t, err)
	require.Contains(t, err.Error(), "exceeds limit")
}

func TestFrameDecoderReportsTruncatedStream(t *testing.T) {
	encoded := EncodeFrame([]byte("partial"), 0)
	decoder := NewFrameDecoder()
	frames, err := decoder.Push(encoded[:4])
	require.NoError(t, err)
	require.Empty(t, frames)

	err = decoder.Finish()
	require.ErrorIs(t, err, ErrIncompleteFrame)
}

func TestFramePayloadInflatesGzip(t *testing.T) {
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	_, err := writer.Write([]byte(`{"invocationEnd":{}}`))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	frame := Frame{Flags: FlagGzip, Payload: buf.Bytes()}
	require.True(t, frame.IsGzip())

	payload, err := FramePayload(frame)
	require.NoError(t, err)
	require.JSONEq(t, `{"invocationEnd":{}}`, string(payload))
}

func TestFrameEndFlag(t *testing.T) {
	frame := Frame{Flags: FlagEnd}
	require.True(t, frame.IsEnd())
	require.False(t, Frame{Flags: FlagGzip}.IsEnd())
}

func TestParseConnectErrorEmptyPayloadIsCleanEnd(t *testing.T) {
	parsed, err := ParseConnectError(nil)
	require.NoError(t, err)
	require.Nil(t, parsed)

	parsed, err = ParseConnectError([]byte(`{"metadata":{}}`))
	require.NoError(t, err)
	require.Nil(t, parsed)
}

func TestParseConnectErrorMapsResourceExhausted(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"error": map[string]any{
			"code":      "8",
			"errorType": "ERROR_RESOURCE_EXHAUSTED",
			"message":   "quota exhausted for this account",
		},
	})
	require.NoError(t, err)

	parsed, err := ParseConnectError(payload)
	require.NoError(t, err)
	require.NotNil(t, parsed)
	require.Equal(t, 429, parsed.Status)
	require.Contains(t, parsed.Error(), "quota exhausted")
}

func TestParseConnectErrorFallsBackToMessageText(t *testing.T) {
	payload := []byte(`{"error":{"message":"Request had invalid authentication credentials"}}`)
	parsed, err := ParseConnectError(payload)
	require.NoError(t, err)
	require.NotNil(t, parsed)
	require.Equal(t, 401, parsed.Status)
}

func TestParseConnectErrorAcceptsBareString(t *testing.T) {
	parsed, err := ParseConnectError([]byte(`{"error":"service unavailable"}`))
	require.NoError(t, err)
	require.NotNil(t, parsed)
	require.Equal(t, 503, parsed.Status)
}

func TestClassifyConnectErrorStatus(t *testing.T) {
	tests := []struct {
		name      string
		code      string
		errorType string
		message   string
		want      int
	}{
		{name: "numeric http code", code: "429", want: 429},
		{name: "sand enum wins over generic code", code: "internal", errorType: "ERROR_UNAUTHENTICATED", want: 401},
		{name: "grpc textual code", code: "PERMISSION_DENIED", want: 403},
		{name: "message deadline", message: "deadline exceeded while waiting", want: 504},
		{name: "unknown defaults to bad gateway", message: "something odd happened", want: 502},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, classifyConnectErrorStatus(tt.code, tt.errorType, tt.message))
		})
	}
}

func TestParseConnectErrorRejectsMalformedJSON(t *testing.T) {
	_, err := ParseConnectError([]byte("{not json"))
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrIncompleteFrame))
}
