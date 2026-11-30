package cursor

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAppendFrameMatchesEncodeFrame(t *testing.T) {
	payload := []byte(`{"invocationResponse":{}}`)
	require.Equal(t, EncodeFrame(payload, 0), AppendFrame(nil, 0, payload))

	dst := make([]byte, 0, 64)
	first := AppendFrame(dst, FlagEnd, payload)
	require.Equal(t, EncodeFrame(payload, FlagEnd), first)
}

func TestWriteFrameRoundTrips(t *testing.T) {
	var sink bytes.Buffer
	require.NoError(t, WriteFrame(&sink, 0, []byte("hello")))
	require.NoError(t, WriteFrame(&sink, FlagEnd, nil))

	decoder := NewFrameDecoder()
	frames, err := decoder.Push(sink.Bytes())
	require.NoError(t, err)
	require.Len(t, frames, 2)
	require.Equal(t, []byte("hello"), frames[0].Payload)
	require.True(t, frames[1].IsEnd())
	require.NoError(t, decoder.Finish())
}

func TestFrameBufferReusesCapacity(t *testing.T) {
	buffer := NewFrameBuffer()
	first := buffer.Frame([]byte("one"), 0)
	require.Equal(t, EncodeFrame([]byte("one"), 0), first)

	buffer.Reset()
	second := buffer.Frame([]byte("two"), 0)
	require.Equal(t, EncodeFrame([]byte("two"), 0), second)
}

func BenchmarkWriteFrame(b *testing.B) {
	var sink discardWriter
	payload := []byte(`{"invocationResponse":{"invocationId":"inv-1","response":{"textPart":{"text":"a"}}}}`)
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	for i := 0; i < b.N; i++ {
		if err := WriteFrame(&sink, 0, payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFrameBufferFrame(b *testing.B) {
	buffer := NewFrameBuffer()
	payload := []byte(`{"invocationResponse":{"invocationId":"inv-1","response":{"textPart":{"text":"a"}}}}`)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		buffer.Frame(payload, 0)
	}
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
