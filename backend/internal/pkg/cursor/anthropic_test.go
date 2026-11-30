package cursor

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func strPtr(value string) *string { return &value }

func TestBuildAnthropicRequestMapsRolesAndSystem(t *testing.T) {
	inv := &InvocationRequest{
		Messages: []Message{
			{Role: RoleSystem, Text: strPtr("You are Cursor.")},
			{Role: RoleUser, Text: strPtr("hi")},
			{Role: RoleAssistant, Text: strPtr("hello")},
			{Role: RoleUser, Text: strPtr("run ls")},
		},
	}

	req, err := BuildAnthropicRequest(inv, "claude-sonnet-4-5", 4096, DefaultCachePolicy())
	require.NoError(t, err)
	require.Equal(t, "claude-sonnet-4-5", req.Model)
	require.Equal(t, 4096, req.MaxTokens)
	require.True(t, req.Stream)

	require.Len(t, req.System, 1)
	require.Equal(t, "You are Cursor.", req.System[0].Text)

	require.Len(t, req.Messages, 3)
	require.Equal(t, "user", req.Messages[0].Role)
	require.Equal(t, "assistant", req.Messages[1].Role)
	require.Equal(t, "run ls", req.Messages[2].Content[0].Text)
	require.NoError(t, ValidateAnthropicRequest(req))
}

func TestBuildAnthropicRequestMergesAdjacentSameRole(t *testing.T) {
	inv := &InvocationRequest{Messages: []Message{
		{Role: RoleUser, Text: strPtr("first")},
		{Role: RoleTool, ToolContent: &ToolContent{Parts: []ToolResult{
			{ToolCallID: "call-1", ToolName: "Bash", Result: json.RawMessage(`{"ok":true}`)},
		}}},
		{Role: RoleUser, Text: strPtr("second")},
	}}

	req, err := BuildAnthropicRequest(inv, "m", 1024, CachePolicy{})
	require.NoError(t, err)
	// user + tool-result + user collapse into one turn: tool results must sit
	// in the same user message as the text that follows them.
	require.Len(t, req.Messages, 1)
	require.Len(t, req.Messages[0].Content, 3)
	require.Equal(t, BlockText, req.Messages[0].Content[0].Type)
	require.Equal(t, BlockToolResult, req.Messages[0].Content[1].Type)
	require.Equal(t, "call-1", req.Messages[0].Content[1].ToolUseID)
	// A non-string result is wrapped as a JSON string, not re-encoded.
	require.JSONEq(t, `"{\"ok\":true}"`, string(req.Messages[0].Content[1].Content))
}

func TestBuildAnthropicRequestMapsToolCallsAndThinking(t *testing.T) {
	inv := &InvocationRequest{
		Messages: []Message{
			{Role: RoleUser, Text: strPtr("run it")},
			{
				Role:           RoleAssistant,
				Text:           strPtr("running"),
				ReasoningParts: []ReasoningPart{{Text: "plan", Signature: "sig-1"}},
				ToolCalls: []ToolCall{{
					ToolCallID: "call-1",
					ToolName:   "Bash",
					Args:       json.RawMessage(`{"command":"ls"}`),
				}},
			},
		},
	}

	// History only keeps its thinking block when the turn enables thinking.
	req, err := BuildAnthropicRequestWithOptions(inv, "m", 2048, BuildOptions{Thinking: true})
	require.NoError(t, err)
	require.Len(t, req.Messages, 2)

	assistant := req.Messages[1].Content
	require.Len(t, assistant, 3)
	require.Equal(t, BlockThinking, assistant[0].Type)
	require.Equal(t, "sig-1", assistant[0].Signature)
	require.Equal(t, BlockText, assistant[1].Type)
	require.Equal(t, BlockToolUse, assistant[2].Type)
	require.Equal(t, "call-1", assistant[2].ID)
	require.JSONEq(t, `{"command":"ls"}`, string(assistant[2].Input))
}

func TestBuildAnthropicRequestMapsImageParts(t *testing.T) {
	inv := &InvocationRequest{Messages: []Message{{
		Role: RoleUser,
		Parts: &ContentParts{Parts: []ContentPart{
			{Text: &TextPart{Text: "what is this"}},
			{Image: &ImagePart{Data: "data:image/png;base64,QUJD"}},
		}},
	}}}

	req, err := BuildAnthropicRequest(inv, "m", 1024, CachePolicy{})
	require.NoError(t, err)
	blocks := req.Messages[0].Content
	require.Len(t, blocks, 2)
	require.Equal(t, BlockText, blocks[0].Type)
	require.Equal(t, BlockImage, blocks[1].Type)
	require.Equal(t, "image/png", blocks[1].Source.MediaType)
	require.Equal(t, "QUJD", blocks[1].Source.Data)
	require.Equal(t, "base64", blocks[1].Source.Type)
}

func TestBuildAnthropicRequestToolsAndCachePolicy(t *testing.T) {
	inv := &InvocationRequest{
		Messages: []Message{
			{Role: RoleSystem, Text: strPtr("sys")},
			{Role: RoleUser, Text: strPtr("one")},
			{Role: RoleAssistant, Text: strPtr("two")},
			{Role: RoleUser, Text: strPtr("three")},
		},
		Tools: []Tool{
			{Name: "Read", Parameters: json.RawMessage(`{"type":"object"}`)},
			{Name: "Bash"},
		},
	}

	req, err := BuildAnthropicRequest(inv, "m", 1024, DefaultCachePolicy())
	require.NoError(t, err)
	require.Len(t, req.Tools, 2)
	require.JSONEq(t, `{"type":"object"}`, string(req.Tools[0].InputSchema))
	// A tool without a schema still needs a valid object schema.
	require.JSONEq(t, `{"type":"object","properties":{}}`, string(req.Tools[1].InputSchema))

	require.NotNil(t, req.Tools[1].CacheControl, "last tool carries a breakpoint")
	require.Nil(t, req.Tools[0].CacheControl)
	require.NotNil(t, req.System[0].CacheControl, "system carries a breakpoint")

	tail := req.Messages[len(req.Messages)-1].Content
	previous := req.Messages[len(req.Messages)-2].Content
	require.NotNil(t, previous[len(previous)-1].CacheControl, "previous turn is the stable tail")
	require.NotNil(t, tail[len(tail)-1].CacheControl, "current turn is the moving breakpoint")

	// Four breakpoints is Anthropic's hard limit.
	count := 0
	if req.Tools[len(req.Tools)-1].CacheControl != nil {
		count++
	}
	for i := range req.System {
		if req.System[i].CacheControl != nil {
			count++
		}
	}
	for i := range req.Messages {
		for j := range req.Messages[i].Content {
			if req.Messages[i].Content[j].CacheControl != nil {
				count++
			}
		}
	}
	require.LessOrEqual(t, count, 4)
}

func TestBuildAnthropicRequestWithoutCachePolicy(t *testing.T) {
	inv := &InvocationRequest{
		Messages: []Message{
			{Role: RoleSystem, Text: strPtr("sys")},
			{Role: RoleUser, Text: strPtr("hi")},
		},
		Tools: []Tool{{Name: "Read"}},
	}
	req, err := BuildAnthropicRequest(inv, "m", 512, CachePolicy{})
	require.NoError(t, err)
	require.Nil(t, req.Tools[0].CacheControl)
	require.Nil(t, req.System[0].CacheControl)
	require.Nil(t, req.Messages[0].Content[0].CacheControl)
}

func TestBuildAnthropicRequestRejectsEmptyPrompt(t *testing.T) {
	_, err := BuildAnthropicRequest(&InvocationRequest{}, "m", 1024, DefaultCachePolicy())
	require.ErrorIs(t, err, ErrEmptyPrompt)

	_, err = BuildAnthropicRequest(&InvocationRequest{
		Messages: []Message{{Role: RoleSystem, Text: strPtr("only system")}},
	}, "m", 1024, DefaultCachePolicy())
	require.ErrorIs(t, err, ErrEmptyPrompt)
}

func TestBuildAnthropicRequestUsesModelConfigMaxTokens(t *testing.T) {
	inv := &InvocationRequest{
		Messages:    []Message{{Role: RoleUser, Text: strPtr("hi")}},
		ModelConfig: &ModelConfig{MaxTokens: 9000},
	}
	req, err := BuildAnthropicRequest(inv, "m", 0, DefaultCachePolicy())
	require.NoError(t, err)
	require.Equal(t, 9000, req.MaxTokens)
	require.NoError(t, ValidateAnthropicRequest(req))
}

func TestValidateAnthropicRequest(t *testing.T) {
	require.Error(t, ValidateAnthropicRequest(nil))
	require.Error(t, ValidateAnthropicRequest(&AnthropicRequest{}))
	require.Error(t, ValidateAnthropicRequest(&AnthropicRequest{Model: "m"}))
	require.Error(t, ValidateAnthropicRequest(&AnthropicRequest{Model: "m", MaxTokens: 1}))
}

func TestNormalizeUsage(t *testing.T) {
	input, output, read, write := NormalizeUsage(&StreamUsage{
		PromptTokens: 100, CompletionTokens: 20, CacheReadTokens: 60, CacheWriteTokens: 10,
	})
	require.Equal(t, 30, input, "input excludes cached parts")
	require.Equal(t, 20, output)
	require.Equal(t, 60, read)
	require.Equal(t, 10, write)

	// Inclusive totals: the whole prompt was a cache read, so billable input is 0.
	input, _, read, write = NormalizeUsage(&StreamUsage{PromptTokens: 50, CacheReadTokens: 50})
	require.Zero(t, input)
	require.Equal(t, 50, read)
	require.Zero(t, write)

	input, _, _, _ = NormalizeUsage((*StreamUsage)(nil))
	require.Zero(t, input)
}

func TestSplitDataURI(t *testing.T) {
	media, data, ok := splitDataURI("data:image/jpeg;base64,/9j/4AAQ")
	require.True(t, ok)
	require.Equal(t, "image/jpeg", media)
	require.Equal(t, "/9j/4AAQ", data)

	_, _, ok = splitDataURI("https://example.com/a.png")
	require.False(t, ok)
	_, _, ok = splitDataURI("data:image/png,notbase64")
	require.False(t, ok)
}

func benchmarkInvocation() *InvocationRequest {
	tools := make([]Tool, 20)
	for i := range tools {
		tools[i] = Tool{
			Name:        "Tool" + string(rune('A'+i)),
			Description: "does a thing with a reasonably long description so the payload resembles a real Cursor turn",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"limit":{"type":"integer"}}}`),
		}
	}
	messages := make([]Message, 0, 41)
	messages = append(messages, Message{Role: RoleSystem, Parts: &ContentParts{Parts: []ContentPart{
		{Text: &TextPart{Text: "You are an AI assistant. Follow the user's instructions carefully."}},
		{Text: &TextPart{Text: "Tool instructions: use the provided tools."}},
	}}})
	for i := 0; i < 20; i++ {
		messages = append(messages, Message{Role: RoleUser, Text: strPtr("please read the file and summarize it")})
		messages = append(messages, Message{
			Role:           RoleAssistant,
			Text:           strPtr("reading the file now"),
			ReasoningParts: []ReasoningPart{{Text: "think", Signature: "sig"}},
			ToolCalls:      []ToolCall{{ToolCallID: "call-1", ToolName: "Read", Args: json.RawMessage(`{"path":"a.go"}`)}},
		})
		messages = append(messages, Message{Role: RoleTool, ToolContent: &ToolContent{Parts: []ToolResult{
			{ToolCallID: "call-1", ToolName: "Read", Result: json.RawMessage(`"package main\n\nfunc main() {}\n"`)},
		}}})
	}
	return &InvocationRequest{Messages: messages, Tools: tools, ModelConfig: &ModelConfig{MaxTokens: 8192}}
}

func BenchmarkBuildAnthropicRequest(b *testing.B) {
	inv := benchmarkInvocation()
	policy := DefaultCachePolicy()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, err := BuildAnthropicRequest(inv, "claude-sonnet-4-5", 8192, policy)
		if err != nil {
			b.Fatal(err)
		}
		// 20 cycles of (user, assistant, tool) collapse to 41 turns: every
		// tool-result turn merges into the user turn that follows it.
		if len(req.Messages) != 41 {
			b.Fatalf("unexpected message count %d", len(req.Messages))
		}
	}
}

func TestBuildAnthropicRequestThinking(t *testing.T) {
	inv := &InvocationRequest{Messages: []Message{
		{Role: RoleUser, Text: strPtr("think about it")},
		{Role: RoleAssistant, Text: strPtr("answer"), ReasoningParts: []ReasoningPart{{Text: "hmm", Signature: "sig"}}},
		{Role: RoleUser, Text: strPtr("continue")},
	}}

	withThinking, err := BuildAnthropicRequestWithOptions(inv, "m", 8192, BuildOptions{
		Cache:    CachePolicy{},
		Thinking: true,
	})
	require.NoError(t, err)
	require.NotNil(t, withThinking.Thinking)
	require.Equal(t, "enabled", withThinking.Thinking.Type)
	require.Equal(t, 4096, withThinking.Thinking.BudgetTokens, "half of max_tokens")
	require.Equal(t, BlockThinking, withThinking.Messages[1].Content[0].Type, "history keeps its thinking block")

	withoutThinking, err := BuildAnthropicRequestWithOptions(inv, "m", 8192, BuildOptions{Cache: CachePolicy{}})
	require.NoError(t, err)
	require.Nil(t, withoutThinking.Thinking)
	for _, block := range withoutThinking.Messages[1].Content {
		require.NotEqual(t, BlockThinking, block.Type, "thinking blocks are illegal without the thinking flag")
	}
}

func TestThinkingBudgetBounds(t *testing.T) {
	cases := []struct {
		maxTokens int
		want      int
		enabled   bool
	}{
		{maxTokens: 512, enabled: false},
		{maxTokens: 2048, want: 1024, enabled: true},
		{maxTokens: 8192, want: 4096, enabled: true},
		{maxTokens: 64000, want: maxThinkingBudget, enabled: true},
	}
	for _, tc := range cases {
		config := thinkingConfig(tc.maxTokens, "")
		if !tc.enabled {
			require.Nil(t, config, "max_tokens %d", tc.maxTokens)
			continue
		}
		require.NotNil(t, config, "max_tokens %d", tc.maxTokens)
		require.Equal(t, tc.want, config.BudgetTokens, "max_tokens %d", tc.maxTokens)
		require.Less(t, config.BudgetTokens, tc.maxTokens, "budget must stay below max_tokens")
	}
}

func TestRequestedModelThinkingEnabled(t *testing.T) {
	enabled := RequestedModel{Parameters: []ModelParameter{{ID: "thinking", Value: "true"}}}
	require.True(t, enabled.ThinkingEnabled())

	upper := RequestedModel{Parameters: []ModelParameter{{ID: "thinking", Value: " TRUE "}}}
	require.True(t, upper.ThinkingEnabled())

	disabled := RequestedModel{Parameters: []ModelParameter{{ID: "thinking", Value: "false"}}}
	require.False(t, disabled.ThinkingEnabled())

	absent := RequestedModel{Parameters: []ModelParameter{{ID: "effort", Value: "high"}}}
	require.False(t, absent.ThinkingEnabled())

	require.False(t, RequestedModel{}.ThinkingEnabled())
}

func TestThinkingBudgetHonorsEffort(t *testing.T) {
	cases := map[string]int{
		"max":    6144, // 8192 * 3/4
		"xhigh":  6144,
		"high":   4096, // half
		"medium": 2730, // a third
		"low":    2048, // a quarter
		"fast":   2048,
		"":       4096, // default
	}
	for effort, want := range cases {
		config := thinkingConfig(8192, effort)
		require.NotNil(t, config, "effort %q", effort)
		require.Equal(t, want, config.BudgetTokens, "effort %q", effort)
		require.Less(t, config.BudgetTokens, 8192)
	}
}

func TestBuildAnthropicRequestContext1MBeta(t *testing.T) {
	inv := &InvocationRequest{Messages: []Message{{Role: RoleUser, Text: strPtr("hi")}}}

	req, err := BuildAnthropicRequestWithOptions(inv, "m", 4096, BuildOptions{Context1M: true})
	require.NoError(t, err)
	require.Equal(t, []string{Context1MBeta}, req.Betas)

	plain, err := BuildAnthropicRequestWithOptions(inv, "m", 4096, BuildOptions{})
	require.NoError(t, err)
	require.Empty(t, plain.Betas)
}

func TestRequestedModelEffortAndContext(t *testing.T) {
	model := RequestedModel{Parameters: []ModelParameter{
		{ID: "effort", Value: "HIGH"},
		{ID: "context", Value: "1M"},
	}}
	require.Equal(t, "high", model.Effort())
	require.True(t, model.Context1M())

	require.Empty(t, RequestedModel{}.Effort())
	require.False(t, RequestedModel{}.Context1M())
	require.False(t, RequestedModel{Parameters: []ModelParameter{{ID: "context", Value: "200k"}}}.Context1M())
}

func TestAdaptiveThinkingShapeForHaiku5(t *testing.T) {
	inv := &InvocationRequest{Messages: []Message{{Role: RoleUser, Text: strPtr("hi")}}}

	// Haiku 5.x rejects the legacy fixed-budget shape outright and requires
	// adaptive thinking plus an effort knob.
	req, err := BuildAnthropicRequestWithOptions(inv, "claude-haiku-5-5", 4096, BuildOptions{
		Thinking: true,
		Effort:   "high",
	})
	require.NoError(t, err)
	require.NotNil(t, req.Thinking)
	require.Equal(t, ThinkingTypeAdaptive, req.Thinking.Type)
	require.Zero(t, req.Thinking.BudgetTokens, "adaptive thinking carries no budget")
	require.NotNil(t, req.OutputConfig)
	require.Equal(t, "high", req.OutputConfig.Effort)

	// Older families keep the fixed budget and never emit output_config.
	legacy, err := BuildAnthropicRequestWithOptions(inv, "claude-opus-5", 4096, BuildOptions{
		Thinking: true,
		Effort:   "high",
	})
	require.NoError(t, err)
	require.NotNil(t, legacy.Thinking)
	require.Equal(t, ThinkingTypeEnabled, legacy.Thinking.Type)
	require.Greater(t, legacy.Thinking.BudgetTokens, 0)
	require.Nil(t, legacy.OutputConfig)
}

func TestNormalizeEffort(t *testing.T) {
	cases := map[string]string{
		"max":    "high",
		"xhigh":  "high",
		"high":   "high",
		"medium": "medium",
		"low":    "low",
		"fast":   "low",
		"":       "",
		"weird":  "",
	}
	for in, want := range cases {
		require.Equal(t, want, normalizeEffort(in), "effort %q", in)
	}
}
