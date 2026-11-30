package cursor

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"strings"
)

// Protocol-level server for POST /aiserver.v1.InferenceService/RunInference.
//
// The handler owns the Cursor side of the exchange: it reads the duplex request
// stream, answers runReady, calls the upstream, and streams invocationResponse
// frames back. Everything that needs gateway state (which account, which model,
// how to bill) sits behind Upstream, so this file stays testable with an
// httptest server and says nothing about sub2api's internals.

// Upstream turns one translated request into an Anthropic SSE stream. Returning
// an error with a non-nil Status lets the gateway report a typed failure to the
// Cursor client.
type Upstream interface {
	Stream(ctx context.Context, req *AnthropicRequest, sessionKey string) (io.ReadCloser, error)
}

// UpstreamError carries a status the client can act on.
type UpstreamError struct {
	Status *Status
	Err    error
}

func (e *UpstreamError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.Status != nil {
		return e.Status.Message
	}
	return "cursor: upstream failure"
}

func (e *UpstreamError) Unwrap() error { return e.Err }

// Completion is reported once a stream ends with token counts, so the gateway
// can bill the turn. It is deliberately a value: holding a pointer to the
// request or the response body would keep both alive in the usage queue.
type Completion struct {
	InvocationID     string
	Model            string
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
}

// Server serves the RunInference endpoint.
type Server struct {
	Upstream Upstream
	// OnComplete, when set, receives the token counts of a finished stream.
	OnComplete func(Completion)
	// ValidateModel, when set, runs once the client's model is known and before
	// any upstream work. It is the hook for group model allowlists: this route
	// cannot use the JSON-body middleware because its body is a live stream.
	// A non-nil status aborts the stream with that error.
	ValidateModel func(model string) *Status
	// MaxFrames bounds how many client frames one stream may send. A Cursor
	// client sends exactly two before the stream starts, so the ceiling only
	// exists to stop a hostile peer from streaming forever.
	MaxFrames int
}

// DefaultMaxFrames is the client-frame ceiling for one stream.
const DefaultMaxFrames = 16

// readFrame reads one Connect envelope from r.
func readFrame(r *bufio.Reader) (Frame, error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return Frame{}, err
	}
	length := binary.BigEndian.Uint32(header[1:])
	if length > MaxFramePayload {
		return Frame{}, errors.New("cursor: client frame exceeds limit")
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return Frame{}, err
	}
	return Frame{Flags: header[0], Payload: payload}, nil
}

type frameSink struct {
	writer  io.Writer
	flusher http.Flusher
	buf     []byte
	dirty   bool
}

func (s *frameSink) write(frame []byte) error {
	if _, err := s.writer.Write(frame); err != nil {
		return err
	}
	s.dirty = true
	return nil
}

func (s *frameSink) flush() {
	if s.dirty && s.flusher != nil {
		s.flusher.Flush()
		s.dirty = false
	}
}

// prepareDuplex makes the exchange readable and writable at the same time.
//
// Both endpoints answer before the request body is finished (runReady unblocks
// invokeModel). HTTP/2 keeps the two streams independent, so nothing is needed
// there. On HTTP/1.1 Go closes the request body as soon as the response is
// flushed, which turns the next frame read into "invalid Read on closed Body";
// EnableFullDuplex is exactly the switch that lifts that restriction, and it is
// the only way to serve deployments whose reverse proxy cannot speak h2c.
//
// A server that does not implement EnableFullDuplex (or refuses it) cannot host
// the duplex exchange, so the caller answers with a clear status instead of
// failing mid-stream.
func prepareDuplex(w http.ResponseWriter, r *http.Request) error {
	if r.ProtoMajor >= 2 {
		return nil
	}
	return http.NewResponseController(w).EnableFullDuplex()
}

// ServeHTTP implements the duplex exchange.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := prepareDuplex(w, r); err != nil {
		http.Error(w, "cursor: RunInference requires a duplex-capable connection", http.StatusHTTPVersionNotSupported)
		return
	}
	// One server serves both endpoints: the single-shot /Stream differs only in
	// the final path segment, so the router can mount this handler once on the
	// InferenceService prefix.
	if strings.HasSuffix(r.URL.Path, "/Stream") {
		s.ServeStream(w, r)
		return
	}
	flusher, _ := w.(http.Flusher)
	w.Header().Set("content-type", ContentTypeConnectJSON)
	w.Header().Set("connect-protocol-version", ProtocolVersion)
	w.WriteHeader(http.StatusOK)

	sink := &frameSink{writer: w, flusher: flusher, buf: make([]byte, 0, 4096)}
	sink.flush()

	reader := bufio.NewReaderSize(r.Body, 16*1024)
	session := NewSession()
	maxFrames := s.MaxFrames
	if maxFrames <= 0 {
		maxFrames = DefaultMaxFrames
	}

	event, err := s.nextEvent(reader, session, maxFrames)
	if err != nil || event == nil || event.Kind != ClientEventRunRequest {
		s.failStream(sink, "", &Status{Code: 3, Message: "expected runRequest"})
		return
	}
	runRequest := event.RunRequest
	requestedModel := runRequest.RequestedModel.ModelID
	if s.ValidateModel != nil {
		if status := s.ValidateModel(requestedModel); status != nil {
			s.failStream(sink, "", status)
			return
		}
	}

	// runReady must reach the client before it will send invokeModel.
	sink.buf = AppendRunReadyFrame(sink.buf[:0], requestedModel)
	if err := sink.write(sink.buf); err != nil {
		return
	}
	sink.flush()

	event, err = s.nextEvent(reader, session, maxFrames)
	if err != nil || event == nil || event.Kind != ClientEventInvokeModel {
		s.failStream(sink, "", &Status{Code: 3, Message: "expected invokeModel"})
		return
	}
	invoke := event.InvokeModel
	invocationID := invoke.InvocationID

	// Extended thinking is a per-model-variant choice on Cursor's wire, so it
	// has to travel from runRequest into the upstream request.
	buildOptions := BuildOptions{
		Cache:     DefaultCachePolicy(),
		Thinking:  runRequest.RequestedModel.ThinkingEnabled(),
		Effort:    runRequest.RequestedModel.Effort(),
		Context1M: runRequest.RequestedModel.Context1M(),
	}
	anthropicReq, err := BuildAnthropicRequestWithOptions(&invoke.Request, requestedModel, 0, buildOptions)
	if err != nil {
		status := &Status{Code: 3, Message: "invalid invocation"}
		if errors.Is(err, ErrEmptyPrompt) {
			status.Message = "invocation carries no usable messages"
		}
		s.failStream(sink, invocationID, status)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// The client may cancel at any point, so its remaining frames are read in
	// the background while this goroutine owns the response writer.
	go func() {
		for remaining := maxFrames - 2; remaining > 0; remaining-- {
			next, err := s.nextEvent(reader, session, 1)
			if err != nil || next == nil {
				return
			}
			if next.Kind == ClientEventCancelInvocation {
				cancel()
				return
			}
		}
	}()

	body, err := s.Upstream.Stream(ctx, anthropicReq, SessionKey(&invoke.Request, r.Header.Get("x-session-id")))
	if err != nil {
		s.failStream(sink, invocationID, statusOf(err))
		return
	}
	defer func() { _ = body.Close() }()

	translator := NewStreamTranslator(invocationID)
	parser := &SSEParser{}
	emit := func(frame []byte) error {
		if err := sink.write(frame); err != nil {
			return err
		}
		return nil
	}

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
	// A stream that ends without message_stop is a failure, not a success.
	_ = translator.Finish(emit)
	sink.flush()

	if s.OnComplete != nil {
		input, output, cacheRead, cacheWrite := translator.Usage()
		if input > 0 || output > 0 || cacheRead > 0 || cacheWrite > 0 {
			s.OnComplete(Completion{
				InvocationID:     invocationID,
				Model:            requestedModel,
				InputTokens:      input,
				OutputTokens:     output,
				CacheReadTokens:  cacheRead,
				CacheWriteTokens: cacheWrite,
			})
		}
	}
}

func (s *Server) nextEvent(reader *bufio.Reader, session *Session, remaining int) (*ClientEvent, error) {
	for i := 0; i < remaining; i++ {
		frame, err := readFrame(reader)
		if err != nil {
			return nil, err
		}
		event, err := session.Handle(frame)
		if err != nil {
			return nil, err
		}
		if event != nil {
			return event, nil
		}
	}
	return nil, errors.New("cursor: too many client frames")
}

func (s *Server) failStream(sink *frameSink, invocationID string, status *Status) {
	sink.buf = AppendInvocationEndFrame(sink.buf[:0], invocationID, status)
	_ = sink.write(sink.buf)
	sink.buf = AppendStreamEndFrame(sink.buf[:0], nil)
	_ = sink.write(sink.buf)
	sink.flush()
}

func statusOf(err error) *Status {
	var upstream *UpstreamError
	if errors.As(err, &upstream) && upstream.Status != nil {
		return upstream.Status
	}
	message := err.Error()
	if index := strings.IndexByte(message, '\n'); index >= 0 {
		message = message[:index]
	}
	return &Status{Code: 13, Message: message}
}
