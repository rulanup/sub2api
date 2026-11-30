package cursor

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Session identity for sticky routing.
//
// Cursor mints a fresh conversationId on every turn and replays the whole
// history, so conversationId cannot key a session: it changes on each request.
// The stable signal is the conversation's opening — the system prompt plus the
// first user message never change once the conversation has started, while
// everything after them grows. Hashing that prefix therefore yields the same key
// for every turn of one conversation and a different key for a different one.
//
// When the client supplies an explicit session header it wins, because two
// conversations that begin with the same text would otherwise collide onto one
// upstream account.

// StickyNamespace prefixes every key this package produces so a cursor session
// can never collide with an OpenAI or Anthropic one in the shared sticky store.
const StickyNamespace = "cursor:"

// sessionKeyPrefixBytes bounds how much of the digest is used. 16 bytes is far
// more than enough to keep keys distinct while staying readable in logs.
const sessionKeyPrefixBytes = 16

// SessionKey returns the sticky-session key for one turn.
func SessionKey(inv *InvocationRequest, clientSessionID string) string {
	if seed := strings.TrimSpace(clientSessionID); seed != "" {
		return StickyNamespace + "sid:" + hashSeed(seed)
	}
	if inv == nil {
		return ""
	}
	var builder strings.Builder
	builder.Grow(256)
	for i := range inv.Messages {
		message := &inv.Messages[i]
		if message.Role != RoleSystem {
			continue
		}
		builder.WriteString(messageText(message))
		builder.WriteByte('\x00')
	}
	// The first user turn is what makes one conversation distinguishable from
	// another; later turns are appended history and must not move the key.
	for i := range inv.Messages {
		message := &inv.Messages[i]
		if message.Role != RoleUser {
			continue
		}
		text := messageText(message)
		if text == "" {
			continue
		}
		builder.WriteString(text)
		break
	}
	seed := builder.String()
	if seed == "" {
		// A conversation with no text at all (images only, for example) cannot
		// be identified by content; callers fall back to no sticky binding
		// rather than pinning every such turn together.
		return ""
	}
	return StickyNamespace + "content:" + hashSeed(seed)
}

// messageText flattens a message's text or parts into one string.
func messageText(message *Message) string {
	if message.Parts != nil {
		var builder strings.Builder
		for i := range message.Parts.Parts {
			if part := &message.Parts.Parts[i]; part.Text != nil {
				builder.WriteString(part.Text.Text)
			}
		}
		if builder.Len() > 0 {
			return builder.String()
		}
	}
	if message.Text != nil {
		return *message.Text
	}
	return ""
}

func hashSeed(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:sessionKeyPrefixBytes])
}
