package cursor

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Connect protocol framing used by Cursor's aiserver endpoints.
//
// Every message on the wire is one envelope:
//
//	| flags (1 byte) | payload length (4 bytes, big endian) | payload |
//
// The flags byte is a bit set: gzip marks a compressed payload, end marks the
// final envelope of a stream. Payloads on the Sand/InferenceService endpoints
// are UTF-8 JSON objects (Connect-JSON); the AgentService endpoints use
// protobuf, which this package does not speak.
const (
	// FlagGzip marks a gzip-compressed payload.
	FlagGzip uint8 = 0x01
	// FlagEnd marks the terminating envelope of a stream.
	FlagEnd uint8 = 0x02

	// ContentTypeConnectJSON is the request content type for Connect-JSON calls.
	ContentTypeConnectJSON = "application/connect+json"
	// ProtocolVersion is the value Cursor's own clients send.
	ProtocolVersion = "1"
	// DefaultUserAgent mirrors connect-es, which Cursor's clients use.
	DefaultUserAgent = "connect-es/1.6.1"

	// MaxFramePayload bounds one decoded envelope. A normal token frame is tiny;
	// the ceiling leaves room for tool arguments while refusing a corrupt length
	// prefix that would otherwise retain unbounded memory.
	MaxFramePayload = 64 << 20
	// MaxGzipDecodeBytes bounds the expansion of a single compressed frame.
	MaxGzipDecodeBytes = 8 << 20
)

// ErrIncompleteFrame reports a stream that ended in the middle of an envelope.
var ErrIncompleteFrame = errors.New("cursor: incomplete connect frame")

// Frame is one decoded Connect envelope.
type Frame struct {
	Flags   uint8
	Payload []byte
}

// IsGzip reports whether the payload is compressed.
func (f Frame) IsGzip() bool { return f.Flags&FlagGzip != 0 }

// IsEnd reports whether this envelope terminates the stream.
func (f Frame) IsEnd() bool { return f.Flags&FlagEnd != 0 }

// EncodeFrame wraps payload in a Connect envelope.
func EncodeFrame(payload []byte, flags uint8) []byte {
	out := make([]byte, 5+len(payload))
	out[0] = flags
	binary.BigEndian.PutUint32(out[1:5], uint32(len(payload)))
	copy(out[5:], payload)
	return out
}

// EncodeJSONFrame marshals v and wraps it in an uncompressed envelope.
func EncodeJSONFrame(v any) ([]byte, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("cursor: encode frame payload: %w", err)
	}
	return EncodeFrame(payload, 0), nil
}

// FrameDecoder reassembles Connect envelopes from an arbitrarily chunked byte
// stream. It handles split envelopes, several envelopes in one chunk, and
// oversized length prefixes. Decompression is left to the caller.
type FrameDecoder struct {
	buf        []byte
	maxPayload int
}

// NewFrameDecoder returns a decoder bounded by MaxFramePayload.
func NewFrameDecoder() *FrameDecoder { return &FrameDecoder{maxPayload: MaxFramePayload} }

// Push appends chunk and returns every envelope that is now complete.
func (d *FrameDecoder) Push(chunk []byte) ([]Frame, error) {
	if len(chunk) > 0 {
		d.buf = append(d.buf, chunk...)
	}
	return d.drain()
}

// Buffered reports how many bytes are held awaiting the rest of an envelope.
func (d *FrameDecoder) Buffered() int { return len(d.buf) }

// Finish reports whether the buffered bytes form a complete stream boundary.
// A non-empty remainder means the upstream closed mid-envelope.
func (d *FrameDecoder) Finish() error {
	if len(d.buf) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %d trailing bytes", ErrIncompleteFrame, len(d.buf))
}

func (d *FrameDecoder) drain() ([]Frame, error) {
	limit := d.maxPayload
	if limit <= 0 {
		limit = MaxFramePayload
	}
	var frames []Frame
	for {
		if len(d.buf) < 5 {
			break
		}
		length := int(binary.BigEndian.Uint32(d.buf[1:5]))
		if length > limit {
			return nil, fmt.Errorf("cursor: frame payload of %d bytes exceeds limit %d", length, limit)
		}
		if len(d.buf) < 5+length {
			break
		}
		payload := make([]byte, length)
		copy(payload, d.buf[5:5+length])
		frames = append(frames, Frame{Flags: d.buf[0], Payload: payload})
		d.buf = d.buf[5+length:]
	}
	if len(d.buf) == 0 {
		d.buf = nil
	}
	return frames, nil
}

// DecodeGzipPayload inflates one compressed envelope payload.
func DecodeGzipPayload(payload []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("cursor: open gzip payload: %w", err)
	}
	defer func() { _ = reader.Close() }()
	out, err := io.ReadAll(io.LimitReader(reader, MaxGzipDecodeBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cursor: read gzip payload: %w", err)
	}
	if len(out) > MaxGzipDecodeBytes {
		return nil, fmt.Errorf("cursor: gzip payload exceeds %d bytes", MaxGzipDecodeBytes)
	}
	return out, nil
}

// FramePayload returns the frame payload, transparently inflating gzip frames.
func FramePayload(frame Frame) ([]byte, error) {
	if !frame.IsGzip() {
		return frame.Payload, nil
	}
	return DecodeGzipPayload(frame.Payload)
}

// ConnectError is a structured error carried by an end-of-stream envelope or a
// non-2xx response body.
type ConnectError struct {
	Status    int
	Code      string
	ErrorType string
	Message   string
	Raw       []byte
}

func (e *ConnectError) Error() string {
	if e == nil {
		return ""
	}
	message := e.Message
	if message == "" {
		message = "connect error"
	}
	if e.Status > 0 {
		return fmt.Sprintf("cursor upstream %d: %s", e.Status, message)
	}
	return "cursor upstream: " + message
}

// ParseConnectError decodes a Connect error envelope payload. It returns
// (nil, nil) for an empty payload or one that carries no error object, which is
// how a clean end-of-stream frame looks.
func ParseConnectError(payload []byte) (*ConnectError, error) {
	if len(payload) == 0 {
		return nil, nil
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("cursor: decode connect error: %w", err)
	}
	raw, ok := parsed["error"]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		// An error carried as a bare string is still an error.
		var text string
		if json.Unmarshal(raw, &text) == nil && strings.TrimSpace(text) != "" {
			return &ConnectError{Status: textualStatus(text), Message: strings.TrimSpace(text), Raw: payload}, nil
		}
		return nil, fmt.Errorf("cursor: decode connect error object: %w", err)
	}
	out := &ConnectError{Raw: payload}
	out.Code = rawString(fields["code"])
	out.ErrorType = rawString(fields["errorType"])
	if out.ErrorType == "" {
		out.ErrorType = rawString(fields["error_type"])
	}
	out.Message = rawString(fields["message"])
	if out.Message == "" {
		out.Message = out.ErrorType
	}
	if out.Message == "" {
		out.Message = out.Code
	}
	out.Status = classifyConnectErrorStatus(out.Code, out.ErrorType, out.Message)
	return out, nil
}

func rawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return strings.TrimSpace(text)
	}
	var number json.Number
	if err := json.Unmarshal(raw, &number); err == nil {
		return number.String()
	}
	return ""
}

// classifyConnectErrorStatus maps Cursor's error vocabulary onto an HTTP status
// so the gateway can reuse the account error policy and failover rules.
func classifyConnectErrorStatus(code, errorType, message string) int {
	if status := sandErrorTypeStatus(errorType); status > 0 {
		return status
	}
	if status := textualStatus(errorType); status > 0 {
		return status
	}
	if status := numericStatus(code); status > 0 {
		return status
	}
	if status := sandErrorTypeStatus(code); status > 0 {
		return status
	}
	if status := textualStatus(code); status > 0 {
		return status
	}
	if status := textualStatus(message); status > 0 {
		return status
	}
	return 502
}

func numericStatus(code string) int {
	if code == "" {
		return 0
	}
	value, err := strconv.Atoi(strings.TrimSpace(code))
	if err != nil {
		return 0
	}
	if value >= 100 && value <= 599 {
		return value
	}
	return 0
}

// sandErrorTypeStatus maps Cursor's Sand error enums onto HTTP statuses.
func sandErrorTypeStatus(value string) int {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "ERROR_UNAUTHENTICATED", "UNAUTHENTICATED", "ERROR_INVALID_TOKEN", "ERROR_TOKEN_EXPIRED":
		return 401
	case "ERROR_PERMISSION_DENIED", "PERMISSION_DENIED", "ERROR_NOT_ENTITLED":
		return 403
	case "ERROR_RESOURCE_EXHAUSTED", "RESOURCE_EXHAUSTED", "ERROR_RATE_LIMITED", "ERROR_QUOTA_EXCEEDED":
		return 429
	case "ERROR_OUTDATED_CLIENT", "ERROR_UNSUPPORTED":
		return 400
	case "ERROR_OVERLOADED", "OVERLOADED":
		return 503
	case "ERROR_NOT_FOUND", "NOT_FOUND":
		return 404
	default:
		return 0
	}
}

// textualStatus classifies a human-readable code or message. Cursor's gateways
// are inconsistent about which field carries the useful signal, so the message
// text is the last resort.
func textualStatus(text string) int {
	normalized := strings.ToUpper(strings.TrimSpace(text))
	if normalized == "" {
		return 0
	}
	if status := numericStatus(normalized); status > 0 {
		return status
	}
	switch {
	case strings.Contains(normalized, "UNAUTHENTICATED"), strings.Contains(normalized, "INVALID_TOKEN"),
		strings.Contains(normalized, "TOKEN_EXPIRED"), strings.Contains(normalized, "UNAUTHORIZED"),
		strings.Contains(normalized, "INVALID AUTHENTICATION"), strings.Contains(normalized, "AUTHENTICATION CREDENTIALS"):
		return 401
	case strings.Contains(normalized, "PERMISSION_DENIED"), strings.Contains(normalized, "FORBIDDEN"),
		strings.Contains(normalized, "NOT_ENTITLED"):
		return 403
	case strings.Contains(normalized, "RESOURCE_EXHAUSTED"), strings.Contains(normalized, "RATE_LIMIT"),
		strings.Contains(normalized, "RATE LIMITED"), strings.Contains(normalized, "QUOTA"),
		strings.Contains(normalized, "TOO MANY REQUESTS"):
		return 429
	case strings.Contains(normalized, "INVALID_ARGUMENT"), strings.Contains(normalized, "OUTDATED_CLIENT"),
		strings.Contains(normalized, "BAD REQUEST"), strings.Contains(normalized, "UPDATE REQUIRED"):
		return 400
	case strings.Contains(normalized, "DEADLINE_EXCEEDED"), strings.Contains(normalized, "DEADLINE EXCEEDED"),
		strings.Contains(normalized, "TIMEOUT"), strings.Contains(normalized, "TIMED OUT"):
		return 504
	case strings.Contains(normalized, "OVERLOADED"), strings.Contains(normalized, "UNAVAILABLE"),
		strings.Contains(normalized, "SERVICE UNAVAILABLE"):
		return 503
	case strings.Contains(normalized, "NOT_FOUND"):
		return 404
	default:
		return 0
	}
}
