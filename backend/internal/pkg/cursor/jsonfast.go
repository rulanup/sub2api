package cursor

// Minimal JSON field scanning for the streaming hot path.
//
// encoding/json costs ~1 µs and two allocations per SSE delta, and a busy
// gateway sees one delta per token. The scanner below walks a flat object and
// returns raw value slices without allocating; string values are unescaped into
// caller-owned storage. It is only used for the two highest-frequency events
// (text and thinking deltas); everything else falls back to encoding/json, so a
// gap in the scanner can never corrupt an uncommon event.

// scanTopLevelField returns the raw JSON value stored under key in a flat
// object. Nested objects or arrays are skipped, never descended into.
func scanTopLevelField(data []byte, key string) ([]byte, bool) {
	if len(data) == 0 || data[0] != '{' {
		return nil, false
	}
	i := 1
	for i < len(data) {
		i = skipSpaceAndCommas(data, i)
		if i >= len(data) || data[i] == '}' {
			return nil, false
		}
		if data[i] != '"' {
			return nil, false
		}
		nameEnd, ok := scanStringEnd(data, i+1)
		if !ok {
			return nil, false
		}
		name := data[i+1 : nameEnd]
		i = nameEnd + 1
		i = skipSpace(data, i)
		if i >= len(data) || data[i] != ':' {
			return nil, false
		}
		i = skipSpace(data, i+1)
		valueEnd, ok := scanValueEnd(data, i)
		if !ok {
			return nil, false
		}
		if string(name) == key {
			return data[i:valueEnd], true
		}
		i = valueEnd
	}
	return nil, false
}

func skipSpace(data []byte, i int) int {
	for i < len(data) {
		switch data[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

func skipSpaceAndCommas(data []byte, i int) int {
	for i < len(data) {
		switch data[i] {
		case ' ', '\t', '\n', '\r', ',':
			i++
		default:
			return i
		}
	}
	return i
}

// scanStringEnd returns the index of the closing quote for the string whose
// content starts at i.
func scanStringEnd(data []byte, i int) (int, bool) {
	for i < len(data) {
		switch data[i] {
		case '\\':
			i += 2
		case '"':
			return i, true
		default:
			i++
		}
	}
	return 0, false
}

// scanValueEnd returns the index one past the value starting at i.
func scanValueEnd(data []byte, i int) (int, bool) {
	if i >= len(data) {
		return 0, false
	}
	switch data[i] {
	case '"':
		end, ok := scanStringEnd(data, i+1)
		if !ok {
			return 0, false
		}
		return end + 1, true
	case '{', '[':
		depth := 0
		for i < len(data) {
			switch data[i] {
			case '"':
				end, ok := scanStringEnd(data, i+1)
				if !ok {
					return 0, false
				}
				i = end + 1
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return 0, false
	default:
		for i < len(data) {
			switch data[i] {
			case ',', '}', ']':
				return i, true
			}
			i++
		}
		return i, true
	}
}

// unescapeRawString decodes the content of a JSON string (without its quotes)
// appended to dst. Unknown escapes are dropped rather than propagated, matching
// encoding/json's leniency for the inputs Anthropic emits.
func unescapeRawString(dst []byte, raw []byte) []byte {
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c != '\\' || i+1 >= len(raw) {
			dst = append(dst, c)
			continue
		}
		i++
		switch raw[i] {
		case '"':
			dst = append(dst, '"')
		case '\\':
			dst = append(dst, '\\')
		case '/':
			dst = append(dst, '/')
		case 'b':
			dst = append(dst, '\b')
		case 'f':
			dst = append(dst, '\f')
		case 'n':
			dst = append(dst, '\n')
		case 'r':
			dst = append(dst, '\r')
		case 't':
			dst = append(dst, '\t')
		case 'u':
			if i+4 < len(raw) {
				code, ok := hex4(raw[i+1 : i+5])
				if ok {
					i += 4
					dst = appendRune(dst, rune(code))
					continue
				}
			}
		default:
			dst = append(dst, raw[i])
		}
	}
	return dst
}

func hex4(raw []byte) (uint32, bool) {
	var value uint32
	for _, c := range raw {
		digit, ok := hexDigit(c)
		if !ok {
			return 0, false
		}
		value = value<<4 | uint32(digit)
	}
	return value, true
}

func hexDigit(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

// appendRune appends the UTF-8 encoding of r, replacing surrogates with U+FFFD.
func appendRune(dst []byte, r rune) []byte {
	if r < 0x80 {
		return append(dst, byte(r))
	}
	if r < 0x800 {
		return append(dst, byte(0xC0|r>>6), byte(0x80|r&0x3F))
	}
	if r >= 0xD800 && r <= 0xDFFF {
		return append(dst, 0xEF, 0xBF, 0xBD)
	}
	return append(dst, byte(0xE0|r>>12), byte(0x80|r>>6&0x3F), byte(0x80|r&0x3F))
}
