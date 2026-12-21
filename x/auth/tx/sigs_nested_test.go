package tx

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
)

// nestedMultisig returns a ModeInfo and a raw signature that nest a
// MultiSignature depth times around one leaf signature.
func nestedMultisig(depth int, leaf []byte) (*tx.ModeInfo, []byte) {
	modeInfo := &tx.ModeInfo{Sum: &tx.ModeInfo_Single_{Single: &tx.ModeInfo_Single{Mode: signing.SignMode_SIGN_MODE_DIRECT}}}
	// prefixes[i] is the field 1 tag and length that wrap level i's payload.
	prefixes := make([][]byte, depth)
	size := len(leaf)
	for i := 0; i < depth; i++ {
		prefix := binary.AppendUvarint([]byte{0x0a}, uint64(size))
		prefixes[i] = prefix
		size += len(prefix)
		modeInfo = &tx.ModeInfo{Sum: &tx.ModeInfo_Multi_{Multi: &tx.ModeInfo_Multi{
			Bitarray:  types.NewCompactBitArray(1),
			ModeInfos: []*tx.ModeInfo{modeInfo},
		}}}
	}
	sig := make([]byte, 0, size)
	for i := depth - 1; i >= 0; i-- {
		sig = append(sig, prefixes[i]...)
	}
	return modeInfo, append(sig, leaf...)
}

func TestModeInfoAndSigToSignatureDataNestedMemory(t *testing.T) {
	const depth = 2000
	leaf := bytes.Repeat([]byte{0xab}, 64*1024)
	modeInfo, sig := nestedMultisig(depth, leaf)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	data, err := ModeInfoAndSigToSignatureData(modeInfo, sig)
	runtime.ReadMemStats(&after)
	require.NoError(t, err)

	// Memory must be linear in the input size, not in depth x leaf size.
	allocated := after.TotalAlloc - before.TotalAlloc
	require.Less(t, allocated, uint64(8*len(sig)), "allocated %d bytes for a %d byte signature", allocated, len(sig))

	for i := 0; i < depth; i++ {
		multi, ok := data.(*signing.MultiSignatureData)
		require.True(t, ok)
		require.Len(t, multi.Signatures, 1)
		data = multi.Signatures[0]
	}
	single, ok := data.(*signing.SingleSignatureData)
	require.True(t, ok)
	require.Equal(t, leaf, single.Signature)
}
