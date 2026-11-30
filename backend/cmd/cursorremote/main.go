package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/cursor"
)

// Remote check against a real deployment over HTTPS + HTTP/2.
func main() {
	base := os.Args[1]
	key := os.Args[2]
	model := os.Args[3]
	mode := "text"
	if len(os.Args) > 4 {
		mode = os.Args[4]
	}

	client := &http.Client{Timeout: 120 * time.Second}

	switch mode {
	case "tools":
		tools := []cursor.Tool{{
			Name:        "get_time",
			Description: "Return the current time in UTC. Call this whenever the user asks for the time.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"zone":{"type":"string"}}}`),
		}}
		r := send(client, base, key, model, []cursor.Message{
			{Role: cursor.RoleUser, Text: ptr("What time is it? Use the get_time tool.")},
		}, tools, false)
		fmt.Printf("tools: text=%q toolCalls=%d complete=%v names=%v frames=%d proto=%d\n",
			r.text, r.toolCalls, r.toolComplete, r.toolNames, r.frames, r.proto)
	case "stream":
		r := sendStream(client, base, key, model)
		fmt.Printf("stream: text=%q frames=%d invocationEndSeen=%v proto=%d\n", r.text, r.frames, r.sawInvocationEnd, r.proto)
	case "thinking":
		r := send(client, base, key, model, []cursor.Message{
			{Role: cursor.RoleUser, Text: ptr("Think carefully: what is 17*23? Answer with the number only.")},
		}, nil, true)
		fmt.Printf("thinking: text=%q thinkingFrames=%d usage=%+v proto=%d\n", r.text, r.thinkingFrames, r.completion, r.proto)
	default:
		system := cursor.Message{Role: cursor.RoleSystem, Text: ptr(longSystem())}
		first := cursor.Message{Role: cursor.RoleUser, Text: ptr("Reply with exactly: ok")}
		r1 := send(client, base, key, model, []cursor.Message{system, first}, nil, false)
		fmt.Printf("turn1: text=%q usage=%+v proto=%d\n", r1.text, r1.completion, r1.proto)
		r2 := send(client, base, key, model, []cursor.Message{
			system, first,
			{Role: cursor.RoleAssistant, Text: ptr(r1.text)},
			{Role: cursor.RoleUser, Text: ptr("Again: ok")},
		}, nil, false)
		fmt.Printf("turn2: text=%q usage=%+v cacheRead=%d\n", r2.text, r2.completion, r2.completion.CacheReadTokens)
	}
}

type result struct {
	text             string
	completion       cursor.Completion
	frames           int
	proto            int
	toolCalls        int
	toolComplete     bool
	toolNames        []string
	thinkingFrames   int
	sawInvocationEnd bool
}

func send(client *http.Client, base, key, model string, messages []cursor.Message, tools []cursor.Tool, thinking bool) result {
	var body bytes.Buffer
	params := []cursor.ModelParameter{}
	if thinking {
		params = append(params, cursor.ModelParameter{ID: "thinking", Value: "true"})
	}
	run, _ := cursor.EncodeJSONFrame(map[string]any{
		"runRequest": map[string]any{
			"conversationId": "remote-conv",
			"requestedModel": map[string]any{"modelId": model, "parameters": params},
			"agentMode":      "agent",
		},
	})
	maxTokens := 512
	if thinking {
		maxTokens = 4096
	}
	request := map[string]any{
		"messages":    messages,
		"modelConfig": map[string]any{"maxTokens": maxTokens},
	}
	if len(tools) > 0 {
		request["tools"] = tools
	}
	invoke, _ := cursor.EncodeJSONFrame(map[string]any{
		"invokeModel": map[string]any{"invocationId": "remote-inv", "request": request},
	})
	_, _ = body.Write(run)
	_, _ = body.Write(invoke)
	return doRequest(client, base+cursor.RunRequestPath, key, &body)
}

func sendStream(client *http.Client, base, key, model string) result {
	var body bytes.Buffer
	frame, _ := cursor.EncodeJSONFrame(map[string]any{
		"messages":       []cursor.Message{{Role: cursor.RoleUser, Text: ptr("Reply with exactly: single")}},
		"requestedModel": map[string]any{"modelId": model},
		"modelId":        model,
		"conversationId": "remote-stream",
		"invocationId":   "remote-stream-inv",
	})
	_, _ = body.Write(frame)
	return doRequest(client, base+cursor.StreamPath, key, &body)
}

func doRequest(client *http.Client, url, key string, body io.Reader) result {
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, url, body)
	req.Header.Set("content-type", cursor.ContentTypeConnectJSON)
	req.Header.Set("authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		fmt.Println("request error:", err)
		os.Exit(1)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		fmt.Printf("http %d: %s\n", resp.StatusCode, detail)
		os.Exit(1)
	}

	out := result{proto: resp.ProtoMajor}
	decoder := cursor.NewFrameDecoder()
	chunk := make([]byte, 8192)
	for {
		n, readErr := resp.Body.Read(chunk)
		if n > 0 {
			frames, _ := decoder.Push(chunk[:n])
			for _, frame := range frames {
				out.frames++
				if os.Getenv("DUMP") != "" {
					fmt.Printf("frame[%d] len=%d flags=%d payload=%s\n", out.frames, len(frame.Payload), frame.Flags, string(frame.Payload))
				}
				if len(frame.Payload) == 0 {
					continue
				}
				var envelope struct {
					InvocationResponse struct {
						Response struct {
							TextPart *struct {
								Text string `json:"text"`
							} `json:"textPart"`
							ThinkingPart *struct {
								Text string `json:"text"`
							} `json:"thinkingPart"`
							ToolCallPart *struct {
								ToolCallID string `json:"toolCallId"`
								ToolName   string `json:"toolName"`
								Args       string `json:"args"`
								IsComplete bool   `json:"isComplete"`
							} `json:"toolCallPart"`
							Usage *struct {
								PromptTokens     int `json:"promptTokens"`
								CompletionTokens int `json:"completionTokens"`
								CacheReadTokens  int `json:"cacheReadTokens"`
							} `json:"usage"`
						} `json:"response"`
					} `json:"invocationResponse"`
					InvocationEnd struct {
						Error *struct {
							Code    int    `json:"code"`
							Message string `json:"message"`
						} `json:"error"`
					} `json:"invocationEnd"`
				}
				if json.Unmarshal(frame.Payload, &envelope) != nil {
					continue
				}
				r := envelope.InvocationResponse.Response
				if r.TextPart != nil {
					out.text += r.TextPart.Text
				}
				if r.ThinkingPart != nil {
					out.thinkingFrames++
				}
				if r.ToolCallPart != nil {
					out.toolCalls++
					if r.ToolCallPart.IsComplete {
						out.toolComplete = true
						out.toolNames = append(out.toolNames, r.ToolCallPart.ToolName)
					}
				}
				if r.Usage != nil {
					out.completion.InputTokens = r.Usage.PromptTokens
					out.completion.OutputTokens = r.Usage.CompletionTokens
					out.completion.CacheReadTokens = r.Usage.CacheReadTokens
				}
				if strings.Contains(string(frame.Payload), "invocationEnd") {
					out.sawInvocationEnd = true
					if envelope.InvocationEnd.Error != nil {
						fmt.Printf("invocation error: code=%d msg=%s\n", envelope.InvocationEnd.Error.Code, envelope.InvocationEnd.Error.Message)
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	return out
}

func ptr(v string) *string { return &v }

func longSystem() string {
	var b strings.Builder
	b.WriteString("You are a coding assistant.\n")
	for b.Len() < 12000 {
		b.WriteString("- The gateway replays the full history each turn so the prompt prefix stays byte-identical.\n")
	}
	return b.String()
}
