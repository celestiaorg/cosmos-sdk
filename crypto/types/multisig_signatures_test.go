package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// FuzzUnmarshalMultiSignatureSignatures checks that the function accepts and
// rejects the same inputs as (*MultiSignature).Unmarshal, with the same
// errors and signatures.
func FuzzUnmarshalMultiSignatureSignatures(f *testing.F) {
	valid, err := (&MultiSignature{Signatures: [][]byte{{1, 2, 3}, {}, {4}}}).Marshal()
	require.NoError(f, err)
	for _, seed := range [][]byte{
		nil,
		{},
		valid,
		append(append([]byte{}, valid...), 0x10, 0x01), // unknown varint field
		append(append([]byte{}, valid...), 0x1a, 0x00), // unknown bytes field
		{0x0a, 0x05, 0x01}, // truncated signature
		{0x08, 0x01},       // field 1 with wrong wire type
		{0x0c},             // end group
		{0x00},             // field 0
		{0x0a, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}, // length overflow
		{0x13, 0x0a, 0x00, 0x14}, // unknown group
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, bz []byte) {
		var want MultiSignature
		wantErr := want.Unmarshal(bz)
		sigs, hasUnrecognized, err := UnmarshalMultiSignatureSignatures(bz)
		if wantErr != nil {
			require.EqualError(t, err, wantErr.Error())
			return
		}
		require.NoError(t, err)
		require.Equal(t, want.Signatures, sigs)
		require.Equal(t, len(want.XXX_unrecognized) > 0, hasUnrecognized)
	})
}
