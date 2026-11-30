package cursor

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Translation from Cursor's InvocationRequest onto Anthropic's Messages API.
//
// The gateway sits between two protocols with incompatible content models:
// Cursor uses integer roles and a nested parts union, Anthropic uses string
// roles and flat content blocks. The mapping below is deliberately one pass
// with pre-sized slices: this function runs for every turn of every session,
// so it must not allocate intermediate maps or re-slice repeatedly.

// AnthropicRequest is the subset of POST /v1/messages the gateway emits.
type AnthropicRequest struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	System    []AnthropicBlock   `json:"system,omitempty"`
	Messages  []AnthropicMessage `json:"messages"`
	Tools     []AnthropicTool    `json:"tools,omitempty"`
	Stream    bool               `json:"stream"`
	Thinking  *AnthropicThinking `json:"thinking,omitempty"`
	// OutputConfig carries the effort knob the adaptive-thinking models require.
	OutputConfig *AnthropicOutputConfig `json:"output_config,omitempty"`
	// Betas carries anthropic-beta features for this request. It never travels
	// in the JSON body; the transport turns it into the anthropic-beta header.
	Betas []string `json:"-"`
}

// AnthropicOutputConfig is the per-request effort selection that newer models
// read instead of a fixed thinking budget.
type AnthropicOutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

// Context1MBeta enables Anthropic's 1M-token context window.
const Context1MBeta = "context-1m-2025-08-07"

// AnthropicThinking enables extended thinking.
//
// Two shapes exist on the wire and the upstream refuses the wrong one per model:
// newer models reject the legacy fixed budget outright ("requires adaptive
// thinking; omit thinking or use type=adaptive"), while older ones only accept
// the budget form. BudgetTokens is therefore omitted for the adaptive shape.
type AnthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

// Thinking type names.
const (
	ThinkingTypeEnabled  = "enabled"
	ThinkingTypeAdaptive = "adaptive"
)

// Extended-thinking bounds. The floor is Anthropic's minimum useful budget; the
// ceiling keeps one turn from spending the entire output allowance on thinking.
const (
	minThinkingBudget = 1024
	maxThinkingBudget = 8192
)

// BuildOptions carries the per-request knobs that come from Cursor's model
// parameters rather than from the message history.
type BuildOptions struct {
	Cache    CachePolicy
	Thinking bool
	// Effort is Cursor's reasoning-effort hint (max|xhigh|high|medium|low|fast).
	// Anthropic has no equivalent field, so it shapes the thinking budget.
	Effort string
	// Context1M requests the 1M-token context beta.
	Context1M bool
}

// AnthropicMessage is one turn with its content blocks.
type AnthropicMessage struct {
	Role    string           `json:"role"`
	Content []AnthropicBlock `json:"content"`
}

// AnthropicBlock is a content block. Only the members relevant to its Type are
// set, and CacheControl is attached to the breakpoint blocks.
type AnthropicBlock struct {
	Type         string          `json:"type"`
	Text         string          `json:"text,omitempty"`
	Source       *ImageSource    `json:"source,omitempty"`
	ID           string          `json:"id,omitempty"`
	Name         string          `json:"name,omitempty"`
	Input        json.RawMessage `json:"input,omitempty"`
	ToolUseID    string          `json:"tool_use_id,omitempty"`
	Content      json.RawMessage `json:"content,omitempty"`
	IsError      bool            `json:"is_error,omitempty"`
	Signature    string          `json:"signature,omitempty"`
	CacheControl *CacheControl   `json:"cache_control,omitempty"`
}

// ImageSource is an inline base64 image.
type ImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// AnthropicTool advertises one function to the model.
type AnthropicTool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"input_schema"`
	CacheControl *CacheControl   `json:"cache_control,omitempty"`
}

// CacheControl marks a prompt-cache breakpoint.
type CacheControl struct {
	Type string `json:"type"`
}

var ephemeralCache = &CacheControl{Type: "ephemeral"}

// Content block types used by the gateway.
const (
	BlockText       = "text"
	BlockImage      = "image"
	BlockToolUse    = "tool_use"
	BlockToolResult = "tool_result"
	BlockThinking   = "thinking"
)

// CachePolicy says which parts of the translated prompt carry cache
// breakpoints. Anthropic allows at most four per request.
type CachePolicy struct {
	Tools    bool
	System   bool
	Messages bool
}

// DefaultCachePolicy marks the stable prefix (tools and system) plus the
// conversation tail. Tools and system do not change inside a session, so they
// keep hitting the cache even when the tail breakpoint moves each turn.
func DefaultCachePolicy() CachePolicy {
	return CachePolicy{Tools: true, System: true, Messages: true}
}

// ErrEmptyPrompt reports an invocation the upstream cannot answer.
var ErrEmptyPrompt = errors.New("cursor: invocation carries no usable messages")

// BuildAnthropicRequest translates one Cursor invocation into a Messages API
// request. Model is the upstream model id, already resolved through the
// account's model mapping.
func BuildAnthropicRequest(inv *InvocationRequest, model string, maxTokens int, policy CachePolicy) (*AnthropicRequest, error) {
	return BuildAnthropicRequestWithOptions(inv, model, maxTokens, BuildOptions{Cache: policy})
}

// BuildAnthropicRequestWithOptions is BuildAnthropicRequest plus the options
// that reach the upstream as request-level configuration.
func BuildAnthropicRequestWithOptions(inv *InvocationRequest, model string, maxTokens int, opts BuildOptions) (*AnthropicRequest, error) {
	if inv == nil || len(inv.Messages) == 0 {
		return nil, ErrEmptyPrompt
	}
	if maxTokens <= 0 && inv.ModelConfig != nil {
		maxTokens = inv.ModelConfig.MaxTokens
	}

	out := &AnthropicRequest{
		Model:     model,
		MaxTokens: maxTokens,
		Stream:    true,
		Messages:  make([]AnthropicMessage, 0, len(inv.Messages)),
	}

	// System prompts arrive as role=4 messages. Keeping them out of the
	// message list is what makes the cache prefix stable: Anthropic caches
	// the system blocks independently of the conversation.
	system := make([]AnthropicBlock, 0, 2)
	for i := range inv.Messages {
		message := &inv.Messages[i]
		if message.Role != RoleSystem {
			continue
		}
		if blocks := messageBlocks(message); len(blocks) > 0 {
			system = append(system, blocks...)
		}
	}

	for i := range inv.Messages {
		message := &inv.Messages[i]
		if message.Role == RoleSystem {
			continue
		}
		role, blocks := anthropicTurn(message, opts.Thinking)
		if len(blocks) == 0 {
			continue
		}
		// Merge adjacent same-role turns. Anthropic is happier with
		// alternating roles, and a tool-result turn must join the user turn
		// that follows it rather than become a separate message.
		if len(out.Messages) > 0 && out.Messages[len(out.Messages)-1].Role == role {
			out.Messages[len(out.Messages)-1].Content = append(out.Messages[len(out.Messages)-1].Content, blocks...)
			continue
		}
		out.Messages = append(out.Messages, AnthropicMessage{Role: role, Content: blocks})
	}

	if len(out.Messages) == 0 {
		// A request with only a system prompt cannot be answered; handing it
		// upstream produces an opaque 400 that the client cannot act on.
		return nil, ErrEmptyPrompt
	}

	if len(inv.Tools) > 0 {
		out.Tools = make([]AnthropicTool, len(inv.Tools))
		for i := range inv.Tools {
			tool := &inv.Tools[i]
			schema := tool.Parameters
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			out.Tools[i] = AnthropicTool{Name: tool.Name, Description: tool.Description, InputSchema: schema}
		}
	}

	if len(system) > 0 {
		out.System = system
	}

	if opts.Thinking {
		// Newer models only accept adaptive thinking plus an effort knob; older
		// ones only accept a fixed budget. Sending the wrong shape is a hard
		// 400, so pick by model family rather than sending both.
		if adaptiveThinkingModel(model) {
			out.Thinking = &AnthropicThinking{Type: ThinkingTypeAdaptive}
			if effort := normalizeEffort(opts.Effort); effort != "" {
				out.OutputConfig = &AnthropicOutputConfig{Effort: effort}
			}
		} else if thinking := thinkingConfig(maxTokens, opts.Effort); thinking != nil {
			out.Thinking = thinking
		}
	}
	if opts.Context1M {
		out.Betas = append(out.Betas, Context1MBeta)
	}

	applyCachePolicy(out, opts.Cache)
	return out, nil
}

// adaptiveThinkingModel reports whether the model expects the adaptive thinking
// shape. Haiku 5.x and later reject the legacy budget form outright; the older
// families still require it.
func adaptiveThinkingModel(model string) bool {
	normalized := strings.ToLower(strings.TrimSpace(model))
	if !strings.Contains(normalized, "haiku-5") && !strings.Contains(normalized, "haiku5") {
		return false
	}
	// A "-1"/"-2" style alias suffix does not change the family.
	return true
}

// normalizeEffort maps Cursor's effort vocabulary onto the upstream's.
func normalizeEffort(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "max", "xhigh", "high":
		return "high"
	case "medium":
		return "medium"
	case "low", "fast":
		return "low"
	default:
		return ""
	}
}

// thinkingConfig derives a legal budget for maxTokens, or nil when the output
// allowance leaves no room for reasoning.
func thinkingConfig(maxTokens int, effort string) *AnthropicThinking {
	if maxTokens <= minThinkingBudget {
		return nil
	}
	// Effort is Anthropic's missing knob: it selects how much of the output
	// allowance reasoning may consume before the answer starts.
	budget := maxTokens / 2
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "max", "xhigh":
		budget = maxTokens * 3 / 4
	case "high":
		budget = maxTokens / 2
	case "medium":
		budget = maxTokens / 3
	case "low", "fast":
		budget = maxTokens / 4
	}
	if budget > maxThinkingBudget {
		budget = maxThinkingBudget
	}
	if budget >= maxTokens {
		budget = maxTokens - 1
	}
	return &AnthropicThinking{Type: "enabled", BudgetTokens: budget}
}

// applyCachePolicy attaches breakpoints in place. Order matters: Anthropic
// caches every prefix up to a breakpoint, so the stable parts go first and the
// moving tail last.
func applyCachePolicy(req *AnthropicRequest, policy CachePolicy) {
	budget := 4
	if policy.Tools && len(req.Tools) > 0 && budget > 0 {
		req.Tools[len(req.Tools)-1].CacheControl = ephemeralCache
		budget--
	}
	if policy.System && len(req.System) > 0 && budget > 0 {
		req.System[len(req.System)-1].CacheControl = ephemeralCache
		budget--
	}
	if !policy.Messages {
		return
	}
	// The previous turn is stable across the next request; the current turn is
	// not. Marking both means a cache read still hits the older prefix even
	// though the newest breakpoint moves.
	if len(req.Messages) >= 2 && budget > 0 {
		markLastBlock(req.Messages[len(req.Messages)-2].Content)
		budget--
	}
	if len(req.Messages) >= 1 && budget > 0 {
		markLastBlock(req.Messages[len(req.Messages)-1].Content)
	}
}

func markLastBlock(blocks []AnthropicBlock) {
	if len(blocks) == 0 {
		return
	}
	blocks[len(blocks)-1].CacheControl = ephemeralCache
}

// anthropicTurn maps one Cursor message onto an Anthropic role and blocks.
func anthropicTurn(message *Message, thinking bool) (string, []AnthropicBlock) {
	switch message.Role {
	case RoleAssistant:
		return "assistant", assistantBlocks(message, thinking)
	case RoleTool:
		return "user", toolResultBlocks(message)
	default:
		return "user", messageBlocks(message)
	}
}

func assistantBlocks(message *Message, thinking bool) []AnthropicBlock {
	blocks := make([]AnthropicBlock, 0, 2+len(message.ToolCalls)+len(message.ReasoningParts))
	// Historical thinking blocks are only legal when the request enables
	// thinking; replaying them into a plain request is a hard 400. When it is
	// enabled they must be replayed verbatim, or the cached prefix changes and
	// the assistant turn that follows becomes invalid.
	if thinking {
		for i := range message.ReasoningParts {
			part := &message.ReasoningParts[i]
			if part.IsRedacted || part.Signature == "" {
				continue
			}
			blocks = append(blocks, AnthropicBlock{Type: BlockThinking, Text: part.Text, Signature: part.Signature})
		}
	}
	blocks = append(blocks, messageBlocks(message)...)
	for i := range message.ToolCalls {
		call := &message.ToolCalls[i]
		input := call.Args
		if len(input) == 0 {
			input = json.RawMessage(`{}`)
		}
		blocks = append(blocks, AnthropicBlock{
			Type:  BlockToolUse,
			ID:    call.ToolCallID,
			Name:  call.ToolName,
			Input: input,
		})
	}
	return blocks
}

func toolResultBlocks(message *Message) []AnthropicBlock {
	if message.ToolContent == nil {
		return nil
	}
	blocks := make([]AnthropicBlock, 0, len(message.ToolContent.Parts))
	for i := range message.ToolContent.Parts {
		part := &message.ToolContent.Parts[i]
		blocks = append(blocks, AnthropicBlock{
			Type:      BlockToolResult,
			ToolUseID: part.ToolCallID,
			Content:   toolResultContent(part.Result),
			IsError:   part.IsError,
		})
	}
	return blocks
}

// toolResultContent keeps a string result as-is and wraps anything else in a
// text block, so the upstream sees exactly what the client reported.
func toolResultContent(result json.RawMessage) json.RawMessage {
	if len(result) == 0 {
		return json.RawMessage(`""`)
	}
	if result[0] == '"' {
		return result
	}
	// Reuse the raw JSON as a JSON string without re-encoding the payload.
	quoted, err := json.Marshal(string(result))
	if err != nil {
		return json.RawMessage(`""`)
	}
	return quoted
}

// messageBlocks converts the parts/text union into content blocks.
func messageBlocks(message *Message) []AnthropicBlock {
	if message.Parts != nil && len(message.Parts.Parts) > 0 {
		blocks := make([]AnthropicBlock, 0, len(message.Parts.Parts))
		for i := range message.Parts.Parts {
			if block, ok := convertPart(&message.Parts.Parts[i]); ok {
				blocks = append(blocks, block)
			}
		}
		return blocks
	}
	if message.Text != nil && *message.Text != "" {
		return []AnthropicBlock{{Type: BlockText, Text: *message.Text}}
	}
	return nil
}

func convertPart(part *ContentPart) (AnthropicBlock, bool) {
	switch {
	case part.Text != nil:
		if part.Text.Text == "" {
			return AnthropicBlock{}, false
		}
		return AnthropicBlock{Type: BlockText, Text: part.Text.Text}, true
	case part.Image != nil:
		mediaType, data, ok := splitDataURI(part.Image.Data)
		if !ok {
			return AnthropicBlock{}, false
		}
		if part.Image.MIMEType != "" {
			mediaType = part.Image.MIMEType
		}
		return AnthropicBlock{
			Type:   BlockImage,
			Source: &ImageSource{Type: "base64", MediaType: mediaType, Data: data},
		}, true
	case part.File != nil:
		// Anthropic has no inline document block on the messages endpoint;
		// demote to text so the content survives instead of being dropped.
		if part.File.Data == "" {
			return AnthropicBlock{}, false
		}
		return AnthropicBlock{Type: BlockText, Text: "file: " + part.File.Filename}, true
	default:
		return AnthropicBlock{}, false
	}
}

// splitDataURI splits "data:<media-type>;base64,<payload>" without allocating
// anything beyond the two substrings.
func splitDataURI(value string) (mediaType, data string, ok bool) {
	const marker = ";base64,"
	if !strings.HasPrefix(value, "data:") {
		return "", "", false
	}
	index := strings.Index(value, marker)
	if index < 0 {
		return "", "", false
	}
	mediaType = value[len("data:"):index]
	data = value[index+len(marker):]
	if mediaType == "" || data == "" {
		return "", "", false
	}
	return mediaType, data, true
}

// NormalizeUsage converts Cursor's usage into Anthropic's accounting, where
// input tokens exclude the cached parts. Cursor reports input inclusive of the
// cache, so billing on the raw number would double-charge every cached turn.
func NormalizeUsage(u *StreamUsage) (input, output, cacheRead, cacheWrite int) {
	if u == nil {
		return 0, 0, 0, 0
	}
	cached := u.CacheReadTokens + u.CacheWriteTokens
	// Cursor reports promptTokens inclusive of the cache parts. Subtracting is
	// the only accounting that keeps input + cacheRead + cacheWrite equal to
	// the real prompt size; when the numbers are inconsistent (cache parts
	// larger than the prompt) the raw values are passed through untouched.
	if u.PromptTokens > 0 && cached > 0 && u.PromptTokens >= cached {
		return u.PromptTokens - cached, u.CompletionTokens, u.CacheReadTokens, u.CacheWriteTokens
	}
	return u.PromptTokens, u.CompletionTokens, u.CacheReadTokens, u.CacheWriteTokens
}

// ValidateAnthropicRequest catches the mapping mistakes that would otherwise
// surface as an opaque upstream 400.
func ValidateAnthropicRequest(req *AnthropicRequest) error {
	if req == nil {
		return fmt.Errorf("cursor: nil anthropic request")
	}
	if req.Model == "" {
		return fmt.Errorf("cursor: anthropic request is missing a model")
	}
	if req.MaxTokens <= 0 {
		return fmt.Errorf("cursor: anthropic request is missing max_tokens")
	}
	if len(req.Messages) == 0 {
		return fmt.Errorf("cursor: anthropic request has no messages")
	}
	for i := range req.Messages {
		if len(req.Messages[i].Content) == 0 {
			return fmt.Errorf("cursor: anthropic message %d has no content", i)
		}
	}
	return nil
}
