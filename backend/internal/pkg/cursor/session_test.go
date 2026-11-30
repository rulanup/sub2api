package cursor

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func sessionInvocation(turns ...Message) *InvocationRequest {
	return &InvocationRequest{Messages: turns}
}

func userTurn(text string) Message      { return Message{Role: RoleUser, Text: &text} }
func assistantTurn(text string) Message { return Message{Role: RoleAssistant, Text: &text} }

func TestSessionKeyIsStableAsHistoryGrows(t *testing.T) {
	system := Message{Role: RoleSystem, Text: strPtr("You are an AI assistant.")}

	turn1 := sessionInvocation(system, userTurn("refactor the parser"))
	turn2 := sessionInvocation(system, userTurn("refactor the parser"), assistantTurn("done"), userTurn("now add tests"))
	turn3 := sessionInvocation(system, userTurn("refactor the parser"), assistantTurn("done"), userTurn("now add tests"), assistantTurn("ok"))

	first := SessionKey(turn1, "")
	require.NotEmpty(t, first)
	require.Equal(t, first, SessionKey(turn2, ""), "appending turns must not move the key")
	require.Equal(t, first, SessionKey(turn3, ""))
	require.True(t, strings.HasPrefix(first, StickyNamespace))
}

func TestSessionKeySeparatesConversations(t *testing.T) {
	a := SessionKey(sessionInvocation(userTurn("explain this file")), "")
	b := SessionKey(sessionInvocation(userTurn("write a migration")), "")
	require.NotEqual(t, a, b)

	// The system prompt is part of the identity: the same opening line under a
	// different system prompt is a different conversation.
	c := SessionKey(sessionInvocation(Message{Role: RoleSystem, Text: strPtr("sys A")}, userTurn("hi")), "")
	d := SessionKey(sessionInvocation(Message{Role: RoleSystem, Text: strPtr("sys B")}, userTurn("hi")), "")
	require.NotEqual(t, c, d)
}

func TestSessionKeyPrefersClientSessionID(t *testing.T) {
	inv := sessionInvocation(userTurn("hello"))
	fromHeader := SessionKey(inv, "  header-session-1  ")
	fromContent := SessionKey(inv, "")
	require.NotEqual(t, fromHeader, fromContent)
	require.Equal(t, fromHeader, SessionKey(inv, "header-session-1"), "whitespace must not create a new key")
	require.Contains(t, fromHeader, "sid:")
	require.Contains(t, fromContent, "content:")
}

func TestSessionKeyUsesPartsText(t *testing.T) {
	withText := sessionInvocation(Message{Role: RoleUser, Text: strPtr("hello there")})
	withParts := sessionInvocation(Message{Role: RoleUser, Parts: &ContentParts{Parts: []ContentPart{
		{Text: &TextPart{Text: "hello "}},
		{Text: &TextPart{Text: "there"}},
	}}})
	require.Equal(t, SessionKey(withText, ""), SessionKey(withParts, ""))
}

func TestSessionKeyEmptyWhenUnidentifiable(t *testing.T) {
	require.Empty(t, SessionKey(nil, ""))
	require.Empty(t, SessionKey(sessionInvocation(), ""))
	require.Empty(t, SessionKey(sessionInvocation(Message{Role: RoleUser}), ""))
	require.Empty(t, SessionKey(sessionInvocation(Message{Role: RoleUser, Parts: &ContentParts{}}), ""))
}

func BenchmarkSessionKey(b *testing.B) {
	inv := sessionInvocation(
		Message{Role: RoleSystem, Text: strPtr("You are an AI assistant with a longish system prompt.")},
		userTurn("refactor the parser"),
		assistantTurn("done"),
		userTurn("now add tests"),
	)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if SessionKey(inv, "") == "" {
			b.Fatal("empty key")
		}
	}
}
