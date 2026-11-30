package cursor

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Cursor's aiserver endpoints expect an `x-cursor-checksum` header that ties a
// request to a client "machine". The value is
//
//	base64(acf(be6(now/1e6))) + machineId + "/" + macMachineId
//
// where acf is the rolling obfuscation helper from Cursor's desktop bundle and
// the machine ids are stable per account. A gateway cannot reproduce a desktop
// install's storage identity, so the ids are derived deterministically from the
// account token: the same account then presents the same machine on every
// request, which is what keeps Cursor's server-side conversation state
// addressable across turns.

// AcfObfuscate applies Cursor's acf rolling obfuscation: each byte is xor-ed
// with the previous result, then advanced by its index.
func AcfObfuscate(input []byte) []byte {
	out := make([]byte, len(input))
	copy(out, input)
	var state byte = 165
	for i := range out {
		current := (out[i] ^ state) + byte(i%256)
		out[i] = current
		state = current
	}
	return out
}

// MachineIDs derives the machine identity pair Cursor expects from an account
// token. Both values are salted SHA-256 hex digests, so they are stable for one
// account and unrelated across accounts.
func MachineIDs(token string) (machineID, macMachineID string) {
	clean := strings.TrimSpace(token)
	if clean == "" {
		return "", ""
	}
	return hashed64Hex(clean, "machineId"), hashed64Hex(clean, "macMachineId")
}

func hashed64Hex(input, salt string) string {
	sum := sha256.Sum256([]byte(input + salt))
	return hex.EncodeToString(sum[:])
}

// Checksum builds the header value for the given machine identity at now.
func Checksum(machineID, macMachineID string, now time.Time) string {
	// Cursor's IDE divides Date.now() by 1e6, i.e. a 6-byte micro-window.
	window := uint64(now.UnixMilli() / 1_000_000)
	raw := [6]byte{
		byte(window >> 40), byte(window >> 32), byte(window >> 24),
		byte(window >> 16), byte(window >> 8), byte(window),
	}
	prefix := base64.StdEncoding.WithPadding(base64.NoPadding).EncodeToString(AcfObfuscate(raw[:]))
	machineID = strings.TrimSpace(machineID)
	macMachineID = strings.TrimSpace(macMachineID)
	switch {
	case machineID == "" && macMachineID == "":
		return prefix
	case macMachineID == "":
		return prefix + machineID
	case machineID == "":
		return prefix + "/" + macMachineID
	default:
		return prefix + machineID + "/" + macMachineID
	}
}

// ChecksumForToken builds the header for an account in one step, using the
// token-derived machine identity.
func ChecksumForToken(token string, now time.Time) string {
	machineID, macMachineID := MachineIDs(token)
	if machineID == "" {
		return ""
	}
	return Checksum(machineID, macMachineID, now)
}

// ChecksumPrefix returns the 8-character base64 prefix for a wall-clock
// instant. Exposed for tests and for callers that need to compare two checksums
// issued inside the same window.
func ChecksumPrefix(now time.Time) string {
	full := Checksum("", "", now)
	if index := strings.IndexAny(full, "/"); index >= 0 {
		return full[:index]
	}
	return full
}

// ValidateChecksum reports a coarse structural problem with a checksum value so
// a misconfiguration surfaces before an upstream 401 does.
func ValidateChecksum(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("cursor: checksum is empty")
	}
	prefix := value
	if index := strings.IndexByte(prefix, '/'); index >= 0 {
		prefix = prefix[:index]
	}
	if len(prefix) < 8 {
		return fmt.Errorf("cursor: checksum prefix is too short")
	}
	if _, err := base64.RawStdEncoding.DecodeString(prefix[:8]); err != nil {
		return fmt.Errorf("cursor: checksum prefix is not base64: %w", err)
	}
	return nil
}
