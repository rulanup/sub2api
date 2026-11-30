package cursor

import (
	"encoding/binary"
	"strconv"
)

// Hand-rolled frame builders for the per-token path.
//
// json.Marshal reflects and allocates on every delta, and a busy stream emits
// one frame per token. These builders reserve the five-byte Connect header,
// write the payload into a reusable buffer, then patch the length, so the whole
// path stays allocation-free once the buffer has grown.

const hexDigits = "0123456789abcdef"

// startFrame reserves a Connect header and reports where the payload begins.
func startFrame(dst []byte) ([]byte, int) {
	dst = append(dst, 0, 0, 0, 0, 0)
	return dst, len(dst)
}

// finishFrame patches the reserved header and returns the completed frame.
func finishFrame(dst []byte, payloadStart int, flags uint8) []byte {
	payloadLen := len(dst) - payloadStart
	binary.BigEndian.PutUint32(dst[payloadStart-4:payloadStart], uint32(payloadLen))
	dst[payloadStart-5] = flags
	return dst
}

// appendJSONString writes s as a JSON string literal.
func appendJSONString(dst []byte, s string) []byte {
	return appendJSONStringBytes(dst, []byte(s))
}

// appendJSONStringBytes writes b as a JSON string literal. Bytes outside UTF-8
// are passed through unchanged: both protocols carry UTF-8 text, and a validator
// here would cost more than the malformed case is worth.
func appendJSONStringBytes(dst []byte, s []byte) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' {
			continue
		}
		dst = append(dst, s[start:i]...)
		switch c {
		case '"':
			dst = append(dst, '\\', '"')
		case '\\':
			dst = append(dst, '\\', '\\')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			dst = append(dst, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0x0f])
		}
		start = i + 1
	}
	dst = append(dst, s[start:]...)
	return append(dst, '"')
}

func appendResponsePrefix(dst []byte, invocationID string) []byte {
	dst = append(dst, `{"invocationResponse":{"invocationId":`...)
	dst = appendJSONString(dst, invocationID)
	return append(dst, `,"response":{`...)
}

// AppendTextFrame appends one assistant text delta.
func AppendTextFrame(dst []byte, invocationID, text string) []byte {
	return AppendTextFrameBytes(dst, invocationID, []byte(text))
}

// AppendTextFrameBytes is AppendTextFrame without the []byte to string
// conversion, which would allocate on every streamed token.
func AppendTextFrameBytes(dst []byte, invocationID string, text []byte) []byte {
	dst, start := startFrame(dst)
	dst = appendResponsePrefix(dst, invocationID)
	dst = append(dst, `"textPart":{"text":`...)
	dst = appendJSONStringBytes(dst, text)
	dst = append(dst, "}}}}"...)
	return finishFrame(dst, start, 0)
}

// AppendThinkingFrame appends one reasoning delta. signature carries Anthropic's
// opaque thinking signature and is sent on the block's last frame.
func AppendThinkingFrame(dst []byte, invocationID, text, signature string, final bool) []byte {
	dst, start := startFrame(dst)
	dst = appendResponsePrefix(dst, invocationID)
	dst = append(dst, `"thinkingPart":{"text":`...)
	dst = appendJSONString(dst, text)
	if signature != "" {
		dst = append(dst, `,"signature":`...)
		dst = appendJSONString(dst, signature)
	}
	if final {
		dst = append(dst, `,"isFinal":true`...)
	}
	dst = append(dst, "}}}}"...)
	return finishFrame(dst, start, 0)
}

// AppendToolCallFrame appends one tool-call frame. args is a JSON string
// fragment; Cursor's client merges fragments and only acts on a complete call
// whose name is known.
func AppendToolCallFrame(dst []byte, invocationID, toolCallID, toolName, args string, complete bool) []byte {
	dst, start := startFrame(dst)
	dst = appendResponsePrefix(dst, invocationID)
	dst = append(dst, `"toolCallPart":{"toolCallId":`...)
	dst = appendJSONString(dst, toolCallID)
	dst = append(dst, `,"toolName":`...)
	dst = appendJSONString(dst, toolName)
	if args != "" {
		dst = append(dst, `,"args":`...)
		dst = appendJSONString(dst, args)
	}
	if complete {
		dst = append(dst, `,"isComplete":true`...)
	}
	dst = append(dst, "}}}}"...)
	return finishFrame(dst, start, 0)
}

// AppendUsageFrame appends one usage frame.
func AppendUsageFrame(dst []byte, invocationID string, u *StreamUsage) []byte {
	dst, start := startFrame(dst)
	dst = appendResponsePrefix(dst, invocationID)
	dst = append(dst, `"usage":{"promptTokens":`...)
	dst = strconv.AppendInt(dst, int64(u.PromptTokens), 10)
	dst = append(dst, `,"completionTokens":`...)
	dst = strconv.AppendInt(dst, int64(u.CompletionTokens), 10)
	if u.CacheReadTokens > 0 {
		dst = append(dst, `,"cacheReadTokens":`...)
		dst = strconv.AppendInt(dst, int64(u.CacheReadTokens), 10)
	}
	if u.CacheWriteTokens > 0 {
		dst = append(dst, `,"cacheWriteTokens":`...)
		dst = strconv.AppendInt(dst, int64(u.CacheWriteTokens), 10)
	}
	dst = append(dst, "}}}}"...)
	return finishFrame(dst, start, 0)
}

// AppendRunReadyFrame appends the runReady envelope.
func AppendRunReadyFrame(dst []byte, modelID string) []byte {
	dst, start := startFrame(dst)
	dst = append(dst, `{"runReady":{"resolvedModel":{"modelId":`...)
	dst = appendJSONString(dst, modelID)
	dst = append(dst, "}}}"...)
	return finishFrame(dst, start, 0)
}

// AppendInvocationEndFrame appends invocationEnd, optionally carrying an error.
func AppendInvocationEndFrame(dst []byte, invocationID string, status *Status) []byte {
	dst, start := startFrame(dst)
	dst = append(dst, `{"invocationEnd":{"invocationId":`...)
	dst = appendJSONString(dst, invocationID)
	if status != nil {
		dst = append(dst, `,"error":{"code":`...)
		dst = strconv.AppendInt(dst, int64(status.Code), 10)
		if status.Message != "" {
			dst = append(dst, `,"message":`...)
			dst = appendJSONString(dst, status.Message)
		}
		dst = append(dst, '}')
	}
	dst = append(dst, "}}"...)
	return finishFrame(dst, start, 0)
}

// AppendStreamEndFrame appends the terminal Connect frame.
func AppendStreamEndFrame(dst []byte, status *Status) []byte {
	dst, start := startFrame(dst)
	if status != nil {
		dst = append(dst, `{"error":{"code":`...)
		if name := grpcCodeName(status.Code); name != "" {
			dst = appendJSONString(dst, name)
		} else {
			dst = strconv.AppendInt(dst, int64(status.Code), 10)
		}
		if status.Message != "" {
			dst = append(dst, `,"message":`...)
			dst = appendJSONString(dst, status.Message)
		}
		dst = append(dst, '}', '}')
	}
	return finishFrame(dst, start, FlagEnd)
}
