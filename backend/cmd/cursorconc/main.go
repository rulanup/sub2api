package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/cursor"
	"golang.org/x/net/http2"
)

// concurrent drives N identical RunInference turns at once. They share the same
// content-derived session key, so the gateway must serialize them.
func main() {
	base := os.Args[1]
	key := os.Args[2]
	model := os.Args[3]

	client := &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, network, addr)
		},
	}}

	const turns = 3
	var wg sync.WaitGroup
	started := time.Now()
	results := make([]string, turns)
	for i := 0; i < turns; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			begin := time.Now()
			text, errText := runOnce(client, base, key, model)
			results[idx] = fmt.Sprintf("#%d elapsed=%.2fs text=%q err=%q", idx, time.Since(begin).Seconds(), text, errText)
		}(i)
	}
	wg.Wait()
	for _, r := range results {
		fmt.Println(r)
	}
	fmt.Printf("total=%.2fs\n", time.Since(started).Seconds())
}

func runOnce(client *http.Client, base, key, model string) (string, string) {
	var body bytes.Buffer
	run, _ := cursor.EncodeJSONFrame(map[string]any{
		"runRequest": map[string]any{
			"conversationId": "conc-conv",
			"requestedModel": map[string]any{"modelId": model},
			"agentMode":      "agent",
		},
	})
	invoke, _ := cursor.EncodeJSONFrame(map[string]any{
		"invokeModel": map[string]any{"invocationId": "conc-inv", "request": map[string]any{
			"messages": []cursor.Message{{
				Role: cursor.RoleUser,
				Text: strPtr("Reply with exactly: serialized"),
			}},
			"modelConfig": map[string]any{"maxTokens": 64},
		}},
	})
	_, _ = body.Write(run)
	_, _ = body.Write(invoke)

	req, _ := http.NewRequest(http.MethodPost, base+cursor.RunRequestPath, &body)
	req.Header.Set("content-type", cursor.ContentTypeConnectJSON)
	req.Header.Set("authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return "", err.Error()
	}
	defer func() { _ = resp.Body.Close() }()

	var text, errText string
	decoder := cursor.NewFrameDecoder()
	chunk := make([]byte, 8192)
	for {
		n, readErr := resp.Body.Read(chunk)
		if n > 0 {
			frames, _ := decoder.Push(chunk[:n])
			for _, frame := range frames {
				if len(frame.Payload) == 0 {
					continue
				}
				var envelope struct {
					InvocationResponse struct {
						Response struct {
							TextPart *struct {
								Text string `json:"text"`
							} `json:"textPart"`
						} `json:"response"`
					} `json:"invocationResponse"`
					InvocationEnd struct {
						Error *struct {
							Code    int    `json:"code"`
							Message string `json:"message"`
						} `json:"error"`
					} `json:"invocationEnd"`
				}
				if json.Unmarshal(frame.Payload, &envelope) == nil {
					if envelope.InvocationResponse.Response.TextPart != nil {
						text += envelope.InvocationResponse.Response.TextPart.Text
					}
					if envelope.InvocationEnd.Error != nil {
						errText = fmt.Sprintf("%d:%s", envelope.InvocationEnd.Error.Code, envelope.InvocationEnd.Error.Message)
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	return text, errText
}

func strPtr(v string) *string { return &v }
