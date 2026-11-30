package cursor

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Downstream half of Cursor's InferenceService/RunInference handshake.
//
// sub2api serves this endpoint so a Cursor client can talk to it: the client
// opens one duplex Connect stream and sends runRequest, then invokeModel, and
// finally finishRun; the gateway answers runReady, a series of
// invocationResponse frames, and invocationEnd. Everything below is the exact
// JSON Cursor's desktop/agent client emits and expects.

// Message roles on this wire are integers, not strings.
const (
	RoleUser      = 1
	RoleAssistant = 2
	RoleTool      = 3
	RoleSystem    = 4
)

// Control flag Cursor's gateway adds to trailer frames. Frames carrying it are
// transport bookkeeping and must be dropped before JSON parsing.
const FlagControl uint8 = 0x80

// RunRequestPath is the duplex endpoint; StreamPath is the one-shot endpoint.
const (
	RunRequestPath = "/aiserver.v1.InferenceService/RunInference"
	StreamPath     = "/aiserver.v1.InferenceService/Stream"
)

// RequestedModel is the model envelope Cursor sends with runRequest.
type RequestedModel struct {
	ModelID      string           `json:"modelId"`
	BuiltInModel bool             `json:"builtInModel,omitempty"`
	MaxMode      bool             `json:"maxMode,omitempty"`
	Parameters   []ModelParameter `json:"parameters,omitempty"`
}

// ModelParameter is a catalog variant knob, e.g. {id:"thinking",value:"true"}.
type ModelParameter struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// Effort returns Cursor's reasoning-effort hint, if the variant carries one.
func (m RequestedModel) Effort() string {
	for _, parameter := range m.Parameters {
		if parameter.ID == "effort" {
			return strings.ToLower(strings.TrimSpace(parameter.Value))
		}
	}
	return ""
}

// Context1M reports whether the variant asks for the 1M-token context window.
func (m RequestedModel) Context1M() bool {
	for _, parameter := range m.Parameters {
		if parameter.ID != "context" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(parameter.Value), "1m") {
			return true
		}
	}
	return false
}

// ThinkingEnabled reports whether the requested model variant asks for
// extended reasoning. Cursor expresses this as a catalog parameter rather than a
// dedicated field, so it has to be read out of the parameter list.
func (m RequestedModel) ThinkingEnabled() bool {
	for _, parameter := range m.Parameters {
		if parameter.ID != "thinking" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(parameter.Value)) {
		case "true", "1", "yes", "on":
			return true
		}
	}
	return false
}

// RoutingTurn is the cheap routing hint Cursor sends alongside runRequest.
type RoutingTurn struct {
	Role int    `json:"role"`
	Text string `json:"text"`
}

// RunRequest is the opening frame of a RunInference stream.
type RunRequest struct {
	ConversationID      string         `json:"conversationId"`
	RequestedModel      RequestedModel `json:"requestedModel"`
	RoutingConversation []RoutingTurn  `json:"routingConversation,omitempty"`
	AgentMode           string         `json:"agentMode,omitempty"`
}

// InvokeModel carries the actual turn. Its request object never repeats the
// fields Cursor's protocol assigns to the run (conversationId, invocationId,
// requestedModel, modelId, ...).
type InvokeModel struct {
	InvocationID string            `json:"invocationId"`
	Request      InvocationRequest `json:"request"`
}

// InvocationRequest is the per-turn payload: history, tools and limits.
type InvocationRequest struct {
	Messages                      []Message    `json:"messages"`
	Tools                         []Tool       `json:"tools,omitempty"`
	AcceptedUnadvertisedToolNames []string     `json:"acceptedUnadvertisedToolNames,omitempty"`
	ModelConfig                   *ModelConfig `json:"modelConfig,omitempty"`
}

// ModelConfig carries per-turn generation limits.
type ModelConfig struct {
	MaxTokens int `json:"maxTokens,omitempty"`
}

// Message is one history entry. Content is a union: exactly one of Text, Parts
// or ToolContent is meaningful, mirroring the oneof Cursor's protobuf encodes.
type Message struct {
	Role           int             `json:"role"`
	Text           *string         `json:"text,omitempty"`
	Parts          *ContentParts   `json:"parts,omitempty"`
	ToolCalls      []ToolCall      `json:"toolCalls,omitempty"`
	ToolContent    *ToolContent    `json:"toolContent,omitempty"`
	ReasoningParts []ReasoningPart `json:"reasoningParts,omitempty"`
}

// ContentParts is nested once more than intuition suggests: Cursor wraps the
// slice in {"parts":[...]} because the field is a protobuf message, not a
// repeated field.
type ContentParts struct {
	Parts []ContentPart `json:"parts"`
}

// ContentPart holds one of text/image/file. Unset members stay nil.
type ContentPart struct {
	Text  *TextPart  `json:"text,omitempty"`
	Image *ImagePart `json:"image,omitempty"`
	File  *FilePart  `json:"file,omitempty"`
}

// TextPart is a plain text fragment.
type TextPart struct {
	Text string `json:"text"`
}

// ImagePart carries a data URI, exactly as Cursor's desktop runtime sends it.
type ImagePart struct {
	Data     string `json:"data"`
	MIMEType string `json:"mimeType,omitempty"`
}

// FilePart carries an inlined document.
type FilePart struct {
	Data      string `json:"data"`
	MediaType string `json:"mediaType,omitempty"`
	Filename  string `json:"filename,omitempty"`
}

// ToolCall is an assistant tool invocation.
type ToolCall struct {
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args,omitempty"`
}

// ToolContent is a tool-result message body (role=RoleTool).
type ToolContent struct {
	Parts []ToolResult `json:"parts"`
}

// ToolResult is one tool outcome.
type ToolResult struct {
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Result     json.RawMessage `json:"result,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
}

// ReasoningPart is replayed historical thinking.
type ReasoningPart struct {
	IsRedacted   bool   `json:"isRedacted,omitempty"`
	Text         string `json:"text,omitempty"`
	Signature    string `json:"signature,omitempty"`
	RedactedData string `json:"redactedData,omitempty"`
	ModelName    string `json:"modelName,omitempty"`
}

// Tool is one advertised function.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// FinishRun and CancelInvocation are the client's closing frames.
type FinishRun struct{}

// CancelInvocation aborts an in-flight invocation.
type CancelInvocation struct {
	InvocationID string `json:"invocationId"`
}

// ResolvedModel is echoed back by the gateway in runReady. Cursor's client
// rejects an empty modelId, so it is authoritative for the model actually used.
type ResolvedModel struct {
	ModelID string `json:"modelId"`
}

// RunReady acknowledges the run and unblocks invokeModel.
type RunReady struct {
	ResolvedModel ResolvedModel `json:"resolvedModel"`
}

// InvocationResponse is one streamed frame of model output.
type InvocationResponse struct {
	InvocationID string   `json:"invocationId"`
	Response     Response `json:"response"`
}

// Response is the protobuf-JSON InferenceStreamResponse. Only the members the
// gateway emits are modelled; Cursor's client tolerates the rest as unknown.
type Response struct {
	TextPart     *TextDelta     `json:"textPart,omitempty"`
	ThinkingPart *ThinkingDelta `json:"thinkingPart,omitempty"`
	ToolCallPart *ToolCallDelta `json:"toolCallPart,omitempty"`
	Usage        *StreamUsage   `json:"usage,omitempty"`
	FinishReason string         `json:"finishReason,omitempty"`
}

// TextDelta is an assistant text fragment.
type TextDelta struct {
	Text    string `json:"text"`
	IsFinal bool   `json:"isFinal,omitempty"`
}

// ThinkingDelta is a reasoning fragment; IsFinal marks the end of the block and
// does not terminate the turn.
type ThinkingDelta struct {
	Text      string `json:"text,omitempty"`
	Signature string `json:"signature,omitempty"`
	IsFinal   bool   `json:"isFinal,omitempty"`
}

// ToolCallDelta streams a tool invocation. Args is a JSON *string fragment* on
// the wire, and the call is only usable once IsComplete is true and ToolName is
// known.
type ToolCallDelta struct {
	ToolCallID string `json:"toolCallId,omitempty"`
	ToolName   string `json:"toolName,omitempty"`
	Args       string `json:"args,omitempty"`
	IsComplete bool   `json:"isComplete,omitempty"`
}

// StreamUsage carries token counts. Cursor reports input inclusive of the cache
// parts, so callers must normalise before billing.
type StreamUsage struct {
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
	CacheReadTokens  int `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
}

// InvocationEnd closes the invocation. Error is Cursor's google.rpc.Status.
type InvocationEnd struct {
	InvocationID string  `json:"invocationId"`
	Error        *Status `json:"error,omitempty"`
}

// Status is a google.rpc.Status as Cursor sends it.
type Status struct {
	Code    int               `json:"code"`
	Message string            `json:"message,omitempty"`
	Details []json.RawMessage `json:"details,omitempty"`
}

// HTTPStatus maps a google.rpc status code onto the HTTP status the gateway
// should report. These are gRPC codes, not HTTP codes: 8 is RESOURCE_EXHAUSTED
// (429), 7 is PERMISSION_DENIED (403).
func (s *Status) HTTPStatus() int {
	if s == nil {
		return 200
	}
	switch s.Code {
	case 1:
		return 499
	case 3, 9:
		return 400
	case 4:
		return 504
	case 5:
		return 404
	case 7:
		return 403
	case 8:
		return 429
	case 12:
		return 501
	case 14:
		return 503
	case 16:
		return 401
	default:
		return 502
	}
}

// EncodeRunReady builds the runReady envelope.
func EncodeRunReady(modelID string) ([]byte, error) {
	return EncodeJSONFrame(map[string]any{
		"runReady": RunReady{ResolvedModel: ResolvedModel{ModelID: modelID}},
	})
}

// EncodeInvocationResponseFrame builds one streamed output envelope.
func EncodeInvocationResponseFrame(invocationID string, response Response) ([]byte, error) {
	return EncodeJSONFrame(map[string]any{
		"invocationResponse": InvocationResponse{InvocationID: invocationID, Response: response},
	})
}

// EncodeInvocationEndFrame builds the closing envelope, with an optional error.
func EncodeInvocationEndFrame(invocationID string, status *Status) ([]byte, error) {
	return EncodeJSONFrame(map[string]any{
		"invocationEnd": InvocationEnd{InvocationID: invocationID, Error: status},
	})
}

// grpcCodeName maps a google.rpc code onto the textual name Cursor's Connect
// error frames use. Both sides then speak one vocabulary: the invocationEnd
// status stays numeric (it is a protobuf Status), while a transport-level error
// frame names the reason so a peer cannot mistake 8 for an HTTP status.
func grpcCodeName(code int) string {
	switch code {
	case 1:
		return "canceled"
	case 2:
		return "unknown"
	case 3:
		return "invalid_argument"
	case 4:
		return "deadline_exceeded"
	case 5:
		return "not_found"
	case 7:
		return "permission_denied"
	case 8:
		return "resource_exhausted"
	case 9:
		return "failed_precondition"
	case 12:
		return "unimplemented"
	case 13:
		return "internal"
	case 14:
		return "unavailable"
	case 16:
		return "unauthenticated"
	default:
		return ""
	}
}

// EncodeEndStreamFrame builds the terminal Connect envelope. An empty end frame
// means "clean end"; carrying an error object reports failure.
func EncodeEndStreamFrame(status *Status) ([]byte, error) {
	if status == nil {
		return EncodeFrame(nil, FlagEnd), nil
	}
	payload, err := json.Marshal(map[string]any{"error": status})
	if err != nil {
		return nil, fmt.Errorf("cursor: encode stream error: %w", err)
	}
	return EncodeFrame(payload, FlagEnd), nil
}

// Phase is the server-side state of one RunInference exchange.
type Phase int

// Phases follow Cursor's own ordering.
const (
	PhaseAwaitRunReady Phase = iota
	PhaseAwaitInvocation
	PhaseFinishing
	PhaseEnded
)

func (p Phase) String() string {
	switch p {
	case PhaseAwaitRunReady:
		return "await_run_ready"
	case PhaseAwaitInvocation:
		return "await_invocation"
	case PhaseFinishing:
		return "finishing"
	case PhaseEnded:
		return "ended"
	default:
		return "unknown"
	}
}

// ClientEventKind identifies which client frame arrived.
type ClientEventKind int

// Client frame kinds.
const (
	ClientEventRunRequest ClientEventKind = iota + 1
	ClientEventInvokeModel
	ClientEventCancelInvocation
	ClientEventFinishRun
)

// ClientEvent is one decoded client frame.
type ClientEvent struct {
	Kind        ClientEventKind
	RunRequest  *RunRequest
	InvokeModel *InvokeModel
	Cancel      *CancelInvocation
}

// Session tracks the handshake state machine for one run.
//
// Ordering rules mirror Cursor's gateway: runRequest only at the start,
// invokeModel only after runReady, and finishRun only once the invocation has
// ended. Violations are errors rather than silent reordering, because a client
// that violates them cannot interpret the frames it gets back.
type Session struct {
	phase          Phase
	conversationID string
	invocationID   string
}

// NewSession returns a session awaiting its runRequest.
func NewSession() *Session { return &Session{phase: PhaseAwaitRunReady} }

// Phase reports the current handshake phase.
func (s *Session) Phase() Phase { return s.phase }

// ConversationID is the run identity supplied by the client. Note that Cursor
// clients mint a fresh one per turn, so it is not a session key for policing a
// conversation; use the replayed history for that.
func (s *Session) ConversationID() string { return s.conversationID }

// InvocationID is the current turn identity.
func (s *Session) InvocationID() string { return s.invocationID }

// Handle decodes one client envelope and advances the state machine.
func (s *Session) Handle(frame Frame) (*ClientEvent, error) {
	if frame.Flags&FlagControl != 0 {
		// Gateway trailer bookkeeping: never a protocol message.
		return nil, nil
	}
	payload, err := FramePayload(frame)
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, nil
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return nil, fmt.Errorf("cursor: decode client frame: %w", err)
	}
	switch {
	case envelope["runRequest"] != nil:
		return s.handleRunRequest(envelope["runRequest"])
	case envelope["invokeModel"] != nil:
		return s.handleInvokeModel(envelope["invokeModel"])
	case envelope["cancelInvocation"] != nil:
		return s.handleCancelInvocation(envelope["cancelInvocation"])
	case envelope["finishRun"] != nil:
		return s.handleFinishRun()
	default:
		return nil, fmt.Errorf("cursor: unexpected client frame %s", summarizeKeys(envelope))
	}
}

func (s *Session) handleRunRequest(raw json.RawMessage) (*ClientEvent, error) {
	if s.phase != PhaseAwaitRunReady {
		return nil, fmt.Errorf("cursor: runRequest received in phase %s", s.phase)
	}
	var request RunRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, fmt.Errorf("cursor: decode runRequest: %w", err)
	}
	if request.RequestedModel.ModelID == "" {
		return nil, fmt.Errorf("cursor: runRequest is missing requestedModel.modelId")
	}
	s.conversationID = request.ConversationID
	// The client waits for runReady before it may send invokeModel.
	s.phase = PhaseAwaitInvocation
	return &ClientEvent{Kind: ClientEventRunRequest, RunRequest: &request}, nil
}

func (s *Session) handleInvokeModel(raw json.RawMessage) (*ClientEvent, error) {
	if s.phase != PhaseAwaitInvocation {
		return nil, fmt.Errorf("cursor: invokeModel received before runReady (phase %s)", s.phase)
	}
	var invoke InvokeModel
	if err := json.Unmarshal(raw, &invoke); err != nil {
		return nil, fmt.Errorf("cursor: decode invokeModel: %w", err)
	}
	if invoke.InvocationID == "" {
		return nil, fmt.Errorf("cursor: invokeModel is missing invocationId")
	}
	s.invocationID = invoke.InvocationID
	return &ClientEvent{Kind: ClientEventInvokeModel, InvokeModel: &invoke}, nil
}

func (s *Session) handleCancelInvocation(raw json.RawMessage) (*ClientEvent, error) {
	if s.phase == PhaseAwaitRunReady {
		return nil, fmt.Errorf("cursor: cancelInvocation received before runRequest")
	}
	var cancel CancelInvocation
	if err := json.Unmarshal(raw, &cancel); err != nil {
		return nil, fmt.Errorf("cursor: decode cancelInvocation: %w", err)
	}
	s.phase = PhaseFinishing
	return &ClientEvent{Kind: ClientEventCancelInvocation, Cancel: &cancel}, nil
}

func (s *Session) handleFinishRun() (*ClientEvent, error) {
	switch s.phase {
	case PhaseAwaitRunReady:
		return nil, fmt.Errorf("cursor: finishRun received before runRequest")
	case PhaseFinishing:
		s.phase = PhaseEnded
	case PhaseEnded:
		// A repeated finishRun is harmless; Cursor's client sends one per turn.
	default:
		return nil, fmt.Errorf("cursor: finishRun received in phase %s before invocationEnd", s.phase)
	}
	return &ClientEvent{Kind: ClientEventFinishRun}, nil
}

// MarkInvocationEnded records that the gateway emitted invocationEnd, which is
// what allows the client's finishRun frame to be accepted.
func (s *Session) MarkInvocationEnded() {
	if s.phase == PhaseAwaitInvocation {
		s.phase = PhaseFinishing
	}
}

func summarizeKeys(envelope map[string]json.RawMessage) string {
	keys := make([]string, 0, len(envelope))
	for key := range envelope {
		keys = append(keys, key)
	}
	return fmt.Sprint(keys)
}
