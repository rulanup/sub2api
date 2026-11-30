package cursor

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAcfObfuscateIsDeterministic(t *testing.T) {
	input := []byte{1, 2, 3, 4, 5, 6}
	first := AcfObfuscate(input)
	second := AcfObfuscate(input)
	require.Equal(t, first, second)
	require.Equal(t, []byte{1, 2, 3, 4, 5, 6}, input, "input must not be mutated")

	// The first byte is xor with the fixed seed.
	require.Equal(t, byte(1^165)+(0%256), first[0])
	// Each following byte chains on the previous output.
	require.Equal(t, byte(2^first[0])+(1%256), first[1])
}

func TestMachineIDsAreStableAndSalted(t *testing.T) {
	machine, mac := MachineIDs("cursor-token-a")
	require.Len(t, machine, 64)
	require.Len(t, mac, 64)
	require.NotEqual(t, machine, mac, "the two salts must differ")

	againMachine, againMac := MachineIDs("  cursor-token-a  ")
	require.Equal(t, machine, againMachine, "surrounding whitespace must not change identity")
	require.Equal(t, mac, againMac)

	otherMachine, _ := MachineIDs("cursor-token-b")
	require.NotEqual(t, machine, otherMachine)

	empty, emptyMac := MachineIDs("")
	require.Empty(t, empty)
	require.Empty(t, emptyMac)
}

func TestChecksumLayoutMatchesDesktop(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	machine, mac := MachineIDs("token")
	value := Checksum(machine, mac, now)

	require.Equal(t, 8+64+1+64, len(value))
	require.True(t, len(value) > 8)
	require.Equal(t, machine+"/"+mac, value[8:])

	prefix := value[:8]
	decoded, err := base64.RawStdEncoding.DecodeString(prefix)
	require.NoError(t, err)
	require.Len(t, decoded, 6, "the prefix encodes the six-byte time window")
}

func TestChecksumWindowAdvancesWithClock(t *testing.T) {
	base := time.UnixMilli(1_700_000_000_000)
	machine, mac := MachineIDs("token")

	same := Checksum(machine, mac, base.Add(500*time.Millisecond))
	require.Equal(t, Checksum(machine, mac, base), same, "sub-second changes stay in the same window")

	// The window is Date.now()/1e6, i.e. roughly 16.7 minutes wide, so only a
	// jump past that boundary changes the prefix.
	withinWindow := Checksum(machine, mac, base.Add(10*time.Minute))
	require.Equal(t, Checksum(machine, mac, base), withinWindow)

	later := Checksum(machine, mac, base.Add(20*time.Minute))
	require.NotEqual(t, Checksum(machine, mac, base), later, "a later window must produce a new prefix")
}

func TestChecksumForTokenAndValidation(t *testing.T) {
	now := time.Now()
	value := ChecksumForToken("token", now)
	require.NoError(t, ValidateChecksum(value))

	require.Empty(t, ChecksumForToken("   ", now))
	require.Error(t, ValidateChecksum(""))
	require.Error(t, ValidateChecksum("short"))
}

func TestChecksumWithoutMacMachineID(t *testing.T) {
	value := Checksum("machine", "", time.UnixMilli(1_700_000_000_000))
	require.Equal(t, 8+len("machine"), len(value))
	require.Equal(t, "machine", value[8:])
}
