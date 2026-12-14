package ante

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
)

func TestSignatureDataToBz(t *testing.T) {
	single := func(b byte) *signing.SingleSignatureData {
		return &signing.SingleSignatureData{Signature: bytes.Repeat([]byte{b}, 64)}
	}
	multi := func(sigs ...signing.SignatureData) *signing.MultiSignatureData {
		return &signing.MultiSignatureData{Signatures: sigs}
	}
	aggregate := func(sigs ...[]byte) []byte {
		bz, err := (&cryptotypes.MultiSignature{Signatures: sigs}).Marshal()
		require.NoError(t, err)
		return bz
	}
	a, b, c := single(1), single(2), single(3)

	t.Run("single", func(t *testing.T) {
		got, err := signatureDataToBz(a)
		require.NoError(t, err)
		require.Equal(t, [][]byte{a.Signature}, got)
	})

	t.Run("multisig", func(t *testing.T) {
		got, err := signatureDataToBz(multi(a, b))
		require.NoError(t, err)
		require.Equal(t, [][]byte{a.Signature, b.Signature, aggregate(a.Signature, b.Signature)}, got)
	})

	t.Run("nested multisig", func(t *testing.T) {
		got, err := signatureDataToBz(multi(multi(a, b), c))
		require.NoError(t, err)
		inner := aggregate(a.Signature, b.Signature)
		require.Equal(t, [][]byte{a.Signature, b.Signature, inner, c.Signature, aggregate(inner, c.Signature)}, got)
	})

	t.Run("empty multisig", func(t *testing.T) {
		got, err := signatureDataToBz(multi(multi(), a))
		require.NoError(t, err)
		require.Equal(t, [][]byte{aggregate(), a.Signature, aggregate(aggregate(), a.Signature)}, got)
	})

	t.Run("output size grows linearly with depth", func(t *testing.T) {
		const depth = 16
		var data signing.SignatureData = a
		wire := a.Signature
		for range depth {
			data = multi(data)
			wire = aggregate(wire)
		}
		got, err := signatureDataToBz(data)
		require.NoError(t, err)
		require.Len(t, got, depth+1)
		require.Equal(t, wire, got[depth])
		total := 0
		for _, bz := range got {
			total += len(bz)
		}
		require.LessOrEqual(t, total, (depth+1)*len(wire))
	})

	t.Run("invalid data", func(t *testing.T) {
		for _, data := range []signing.SignatureData{nil, multi(nil), multi(a, multi(nil))} {
			var err error
			require.NotPanics(t, func() { _, err = signatureDataToBz(data) })
			require.Error(t, err)
		}
	})
}
