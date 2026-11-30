package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
)

// capture stands in for the upstream provider so the exact request body the
// gateway emits can be inspected. It answers with a fixed Anthropic SSE stream.
func main() {
	addr := ":18081"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	failFirst := 0
	if v := os.Getenv("FAIL_FIRST"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			failFirst = parsed
		}
	}
	var mu sync.Mutex
	count := 0
	http.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		count++
		n := count
		mu.Unlock()
		_ = os.WriteFile(fmt.Sprintf("capture-%d.json", n), body, 0o644)
		var head strings.Builder
		for _, key := range []string{"x-api-key", "authorization", "anthropic-version", "anthropic-beta", "content-type", "accept"} {
			if v := r.Header.Get(key); v != "" {
				head.WriteString(key + ": " + v + "\n")
			}
		}
		_ = os.WriteFile(fmt.Sprintf("capture-%d.headers", n), []byte(head.String()), 0o644)

		// FAIL_FIRST=N makes the first N requests fail with 503 so account
		// failover can be exercised without a second real upstream.
		if failFirst > 0 && n <= failFirst {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"mock upstream is overloaded"}}`)
			return
		}

		w.Header().Set("content-type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		write := func(s string) {
			_, _ = io.WriteString(w, s)
			if flusher != nil {
				flusher.Flush()
			}
		}
		write("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":0}}}\n\n")
		write("event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\"}}\n\n")
		write("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"captured\"}}\n\n")
		write("event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		write("event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"input_tokens\":111,\"output_tokens\":7,\"cache_read_input_tokens\":222,\"cache_creation_input_tokens\":33}}\n\n")
		write("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	})
	_ = http.ListenAndServe(addr, nil)
}
