package cursor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// Single-shot variant of the endpoint: POST .../InferenceService/Stream.
//
// Cursor uses this shape for turns without tools: one request frame carrying the
// whole history, then a stream of the same response objects RunInference sends,
// ending with a Connect END frame instead of an invocationEnd envelope. Sharing
// the translator means both endpoints produce identical frame semantics.

// StreamRequest is the single request frame of the /Stream endpoint.
type StreamRequest struct {
	Messages       []Message      `json:"messages"`
	RequestedModel RequestedModel `json:"requestedModel"`
	ModelID        string         `json:"modelId"`
	ConversationID string         `json:"conversationId"`
	InvocationID   string         `json:"invocationId"`
	Tools          []Tool         `json:"tools,omitempty"`
	ModelConfig    *ModelConfig   `json:"modelConfig,omitempty"`
}

// ResolvedModelID returns the model the client asked for, tolerating the older
// shape that only carried the top-level field.
func (r *StreamRequest) ResolvedModelID() string {
	if id := r.RequestedModel.ModelID; id != "" {
		return id
	}
	return r.ModelID
}

// Invocation flattens the single-shot shape onto the invocation shape the
// translator and the upstream translation already understand.
func (r *StreamRequest) Invocation() *InvocationRequest {
	if r == nil {
		return nil
	}
	return &InvocationRequest{
		Messages:    r.Messages,
		Tools:       r.Tools,
		ModelConfig: r.ModelConfig,
	}
}

// ServeStream implements POST /aiserver.v1.InferenceService/Stream.
func (s *Server) ServeStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := prepareDuplex(w, r); err != nil {
		http.Error(w, "cursor: Stream requires a duplex-capable connection", http.StatusHTTPVersionNotSupported)
		return
	}
	flusher, _ := w.(http.Flusher)
	w.Header().Set("content-type", ContentTypeConnectJSON)
	w.Header().Set("connect-protocol-version", ProtocolVersion)
	w.WriteHeader(http.StatusOK)

	sink := &frameSink{writer: w, flusher: flusher, buf: make([]byte, 0, 4096)}
	sink.flush()

	frame, err := readFrame(bufio.NewReaderSize(r.Body, 16*1024))
	if err != nil {
		s.failStream(sink, "", &Status{Code: 3, Message: "expected a request frame"})
		return
	}
	payload, err := FramePayload(frame)
	if err != nil {
		s.failStream(sink, "", &Status{Code: 3, Message: "could not decode the request frame"})
		return
	}
	var request StreamRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		s.failStream(sink, "", &Status{Code: 3, Message: "malformed request frame"})
		return
	}
	model := request.ResolvedModelID()
	if model == "" {
		s.failStream(sink, request.InvocationID, &Status{Code: 3, Message: "request frame is missing a model"})
		return
	}
	if s.ValidateModel != nil {
		if status := s.ValidateModel(model); status != nil {
			s.failStream(sink, request.InvocationID, status)
			return
		}
	}

	buildOptions := BuildOptions{
		Cache:     DefaultCachePolicy(),
		Thinking:  request.RequestedModel.ThinkingEnabled(),
		Effort:    request.RequestedModel.Effort(),
		Context1M: request.RequestedModel.Context1M(),
	}
	anthropicReq, err := BuildAnthropicRequestWithOptions(request.Invocation(), model, 0, buildOptions)
	if err != nil {
		status := &Status{Code: 3, Message: "invalid invocation"}
		if errors.Is(err, ErrEmptyPrompt) {
			status.Message = "invocation carries no usable messages"
		}
		s.failStream(sink, request.InvocationID, status)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	body, err := s.Upstream.Stream(ctx, anthropicReq, SessionKey(request.Invocation(), r.Header.Get("x-session-id")))
	if err != nil {
		s.failStream(sink, request.InvocationID, statusOf(err))
		return
	}
	defer func() { _ = body.Close() }()

	translator := NewStreamTranslator(request.InvocationID)
	translator.SuppressInvocationEnd = true
	parser := &SSEParser{}
	emit := func(frame []byte) error { return sink.write(frame) }

	chunk := make([]byte, 32*1024)
	for {
		n, readErr := body.Read(chunk)
		if n > 0 {
			if err := parser.Feed(chunk[:n], func(event, data []byte) error {
				return translator.Handle(event, data, emit)
			}); err != nil {
				break
			}
			sink.flush()
		}
		if readErr != nil {
			break
		}
	}
	_ = translator.Finish(emit)
	sink.flush()

	if s.OnComplete != nil {
		input, output, cacheRead, cacheWrite := translator.Usage()
		if input > 0 || output > 0 || cacheRead > 0 || cacheWrite > 0 {
			s.OnComplete(Completion{
				InvocationID:     request.InvocationID,
				Model:            model,
				InputTokens:      input,
				OutputTokens:     output,
				CacheReadTokens:  cacheRead,
				CacheWriteTokens: cacheWrite,
			})
		}
	}
}
