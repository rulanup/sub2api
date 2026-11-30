package cursor

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
)

// Anthropic SSE to Cursor invocationResponse frames.
//
// The gateway owns the write side of one duplex stream, so the translator is
// deliberately single-threaded per stream: it is fed upstream bytes, emits
// frames, and never blocks on anything but the writer callback.

// ErrUpstreamStream reports a stream the upstream itself reported as failed.
var ErrUpstreamStream = errors.New("cursor: upstream stream error")

// StreamTranslator converts Anthropic streaming events into Cursor frames.
type StreamTranslator struct {
	invocationID string
	buf          []byte
	text         []byte
	blocks       []blockState
	usage        StreamUsage
	usageSeen    bool
	ended        bool
	// SuppressInvocationEnd selects the single-shot /Stream shape: the frames
	// are the same, but that endpoint ends on a Connect END frame and has no
	// invocationEnd envelope.
	SuppressInvocationEnd bool
}

// textDeltaKind is the delta type handled by the allocation-free scanner.
var textDeltaKind = []byte("text_delta")

type blockState struct {
	kind string
	id   string
	name string
	args []byte
}

// NewStreamTranslator returns a translator for one invocation.
func NewStreamTranslator(invocationID string) *StreamTranslator {
	return &StreamTranslator{
		invocationID: invocationID,
		buf:          make([]byte, 0, 512),
		text:         make([]byte, 0, 128),
	}
}

// Ended reports whether the translator already emitted invocationEnd.
func (t *StreamTranslator) Ended() bool { return t.ended }

// Usage returns the accumulated token counts, normalised for billing.
func (t *StreamTranslator) Usage() (input, output, cacheRead, cacheWrite int) {
	return t.usage.PromptTokens, t.usage.CompletionTokens, t.usage.CacheReadTokens, t.usage.CacheWriteTokens
}

// cursorUsage converts the accumulated Anthropic numbers into Cursor's shape,
// where promptTokens is inclusive of the cache parts. Cursor's client subtracts
// them again, so reporting the exclusive number would understate the prompt.
func (t *StreamTranslator) cursorUsage() StreamUsage {
	return StreamUsage{
		PromptTokens:     t.usage.PromptTokens + t.usage.CacheReadTokens + t.usage.CacheWriteTokens,
		CompletionTokens: t.usage.CompletionTokens,
		CacheReadTokens:  t.usage.CacheReadTokens,
		CacheWriteTokens: t.usage.CacheWriteTokens,
	}
}

// Handle consumes one Anthropic SSE event and writes the resulting frames.
func (t *StreamTranslator) Handle(event, data []byte, emit func([]byte) error) error {
	if t.ended {
		return nil
	}
	// Fast path for the highest-frequency event. A text delta arrives once per
	// token, and encoding/json costs ~1 µs plus two allocations on every one;
	// the scanner below returns slices into data and unescapes into t.text, so
	// the whole delta is emitted without allocating.
	if delta, ok := scanTopLevelField(data, "delta"); ok {
		if kind, ok := scanTopLevelField(delta, "type"); ok && len(kind) > 2 &&
			kind[0] == '"' && kind[len(kind)-1] == '"' &&
			bytes.Equal(kind[1:len(kind)-1], textDeltaKind) {
			if text, ok := scanTopLevelField(delta, "text"); ok && len(text) >= 2 && text[0] == '"' {
				t.text = unescapeRawString(t.text[:0], text[1:len(text)-1])
				if len(t.text) == 0 {
					return nil
				}
				t.buf = AppendTextFrameBytes(t.buf[:0], t.invocationID, t.text)
				return emit(t.buf)
			}
			return nil
		}
	}
	var parsed anthropicEvent
	if err := json.Unmarshal(data, &parsed); err != nil {
		// A malformed keep-alive or unknown event must not kill a live stream.
		return nil
	}
	kind := parsed.Type
	if kind == "" {
		kind = string(event)
	}

	switch kind {
	case "message_start":
		t.observeUsage(parsed.Message)
	case "content_block_start":
		t.startBlock(parsed.Index, parsed.ContentBlock)
	case "content_block_delta":
		return t.delta(parsed.Index, parsed.Delta, emit)
	case "content_block_stop":
		return t.stopBlock(parsed.Index, emit)
	case "message_delta":
		t.mergeUsage(parsed.Usage)
	case "message_stop":
		return t.finish(emit, nil)
	case "error":
		return t.finish(emit, upstreamStatus(parsed.Error))
	}
	return nil
}

// Finish closes the stream if the upstream ended without a message_stop. A
// truncated upstream must not look like success.
func (t *StreamTranslator) Finish(emit func([]byte) error) error {
	if t.ended {
		return nil
	}
	return t.finish(emit, &Status{Code: 14, Message: "upstream stream ended unexpectedly"})
}

func (t *StreamTranslator) observeUsage(message *anthropicMessageStart) {
	if message == nil {
		return
	}
	t.mergeUsage(message.Usage)
}

// mergeUsage folds a usage object from any event into the running totals.
//
// Anthropic reports input tokens on message_start and output tokens on
// message_delta, but plenty of Anthropic-compatible providers zero the
// message_start usage and report everything on the final message_delta. Taking
// the first non-zero value for the input/cache counters and the latest output
// count covers both shapes; overwriting the input counters would let a
// zero-initialised start event erase real usage and silently under-bill.
func (t *StreamTranslator) mergeUsage(usage *anthropicUsage) {
	if usage == nil {
		return
	}
	if usage.InputTokens > 0 && t.usage.PromptTokens == 0 {
		t.usage.PromptTokens = usage.InputTokens
	}
	if usage.CacheCreationInputTokens > 0 && t.usage.CacheWriteTokens == 0 {
		t.usage.CacheWriteTokens = usage.CacheCreationInputTokens
	}
	if usage.CacheReadInputTokens > 0 && t.usage.CacheReadTokens == 0 {
		t.usage.CacheReadTokens = usage.CacheReadInputTokens
	}
	if usage.OutputTokens > 0 {
		t.usage.CompletionTokens = usage.OutputTokens
	}
	if usage.InputTokens > 0 || usage.OutputTokens > 0 || usage.CacheReadInputTokens > 0 || usage.CacheCreationInputTokens > 0 {
		t.usageSeen = true
	}
}

func (t *StreamTranslator) ensureBlock(index int) *blockState {
	for len(t.blocks) <= index {
		t.blocks = append(t.blocks, blockState{})
	}
	return &t.blocks[index]
}

func (t *StreamTranslator) startBlock(index int, block *anthropicContentBlock) {
	if block == nil {
		return
	}
	state := t.ensureBlock(index)
	state.kind = block.Type
	state.id = block.ID
	state.name = block.Name
	state.args = state.args[:0]
}

func (t *StreamTranslator) delta(index int, delta *anthropicDelta, emit func([]byte) error) error {
	if delta == nil {
		return nil
	}
	switch delta.Type {
	case "text_delta":
		if delta.Text == "" {
			return nil
		}
		t.buf = AppendTextFrame(t.buf[:0], t.invocationID, delta.Text)
		return emit(t.buf)
	case "thinking_delta":
		if delta.Thinking == "" {
			return nil
		}
		t.buf = AppendThinkingFrame(t.buf[:0], t.invocationID, delta.Thinking, "", false)
		return emit(t.buf)
	case "signature_delta":
		// The signature closes the thinking block; Cursor replaces, never appends.
		t.buf = AppendThinkingFrame(t.buf[:0], t.invocationID, "", delta.Signature, true)
		return emit(t.buf)
	case "input_json_delta":
		state := t.ensureBlock(index)
		state.args = append(state.args, delta.PartialJSON...)
		return nil
	default:
		return nil
	}
}

func (t *StreamTranslator) stopBlock(index int, emit func([]byte) error) error {
	if index < 0 || index >= len(t.blocks) {
		return nil
	}
	state := &t.blocks[index]
	if state.kind != "tool_use" || state.name == "" {
		return nil
	}
	// A tool call is only usable once its name and complete argument JSON are
	// known; Cursor's client drops partial calls, so the frame is emitted here.
	t.buf = AppendToolCallFrame(t.buf[:0], t.invocationID, state.id, state.name, string(state.args), true)
	if err := emit(t.buf); err != nil {
		return err
	}
	state.kind = ""
	return nil
}

func (t *StreamTranslator) finish(emit func([]byte) error, status *Status) error {
	t.ended = true
	if status == nil && t.usageSeen {
		usage := t.cursorUsage()
		t.buf = AppendUsageFrame(t.buf[:0], t.invocationID, &usage)
		if err := emit(t.buf); err != nil {
			return err
		}
	}
	if t.SuppressInvocationEnd {
		// /Stream reports failures inside the END frame itself.
		t.buf = AppendStreamEndFrame(t.buf[:0], status)
		if err := emit(t.buf); err != nil {
			return err
		}
	} else {
		t.buf = AppendInvocationEndFrame(t.buf[:0], t.invocationID, status)
		if err := emit(t.buf); err != nil {
			return err
		}
		t.buf = AppendStreamEndFrame(t.buf[:0], nil)
		if err := emit(t.buf); err != nil {
			return err
		}
	}
	if status != nil {
		return ErrUpstreamStream
	}
	return nil
}

// upstreamStatus maps an Anthropic error event onto a google.rpc status.
func upstreamStatus(err *anthropicError) *Status {
	if err == nil {
		return &Status{Code: 13, Message: "upstream error"}
	}
	code := 13
	switch err.Type {
	case "overloaded_error":
		code = 14
	case "rate_limit_error":
		code = 8
	case "authentication_error":
		code = 16
	case "permission_error":
		code = 7
	case "not_found_error":
		code = 5
	case "invalid_request_error":
		code = 3
	case "api_error":
		code = 13
	}
	message := err.Message
	if message == "" {
		message = err.Type
	}
	return &Status{Code: code, Message: message}
}

// anthropicEvent is the union of every event the gateway reacts to. Reusing one
// value per stream keeps the decode path to a single allocation per event.
type anthropicEvent struct {
	Type         string                 `json:"type"`
	Index        int                    `json:"index"`
	Message      *anthropicMessageStart `json:"message"`
	ContentBlock *anthropicContentBlock `json:"content_block"`
	Delta        *anthropicDelta        `json:"delta"`
	Usage        *anthropicUsage        `json:"usage"`
	Error        *anthropicError        `json:"error"`
}

type anthropicMessageStart struct {
	Model string          `json:"model"`
	Usage *anthropicUsage `json:"usage"`
}

type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

type anthropicContentBlock struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type anthropicDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Thinking    string `json:"thinking"`
	Signature   string `json:"signature"`
	PartialJSON string `json:"partial_json"`
	StopReason  string `json:"stop_reason"`
}

type anthropicError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// ParseRetryAfter is a small helper for callers that read upstream headers.
func ParseRetryAfter(value string) (int, bool) {
	if value == "" {
		return 0, false
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 0 {
		return 0, false
	}
	return seconds, true
}
