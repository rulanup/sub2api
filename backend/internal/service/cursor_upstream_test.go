//go:build unit

package service

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCursorAnthropicURL(t *testing.T) {
	cases := map[string]string{
		"https://api.anthropic.com":      "https://api.anthropic.com/v1/messages",
		"https://api.anthropic.com/":     "https://api.anthropic.com/v1/messages",
		"https://api.anthropic.com/v1":   "https://api.anthropic.com/v1/messages",
		"https://api.anthropic.com/v1/":  "https://api.anthropic.com/v1/messages",
		"https://proxy.example.com/team": "https://proxy.example.com/team/v1/messages",
	}
	for base, want := range cases {
		require.Equal(t, want, cursorAnthropicURL(base), "base %q", base)
	}
}

func TestCursorStatusForHTTP(t *testing.T) {
	cases := map[int]int{
		http.StatusBadRequest:            3,
		http.StatusUnprocessableEntity:   3,
		http.StatusRequestEntityTooLarge: 3,
		http.StatusUnauthorized:          16,
		http.StatusForbidden:             7,
		http.StatusNotFound:              5,
		http.StatusTooManyRequests:       8,
		http.StatusGatewayTimeout:        4,
		http.StatusServiceUnavailable:    14,
		http.StatusInternalServerError:   13,
		http.StatusBadGateway:            13,
	}
	for status, want := range cases {
		require.Equal(t, want, cursorStatusForHTTP(status), "status %d", status)
	}
}
