package tx_test

import (
	"testing"

	"github.com/cosmos/gogoproto/proto"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/codec"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	signingtypes "github.com/cosmos/cosmos-sdk/types/tx/signing"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
)

// nestedMultisig returns a mode info and signature that wrap one single
// signer in depth levels of multisig.
func nestedMultisig(t *testing.T, depth int) (*txtypes.ModeInfo, []byte) {
	t.Helper()
	mode := &txtypes.ModeInfo{Sum: &txtypes.ModeInfo_Single_{Single: &txtypes.ModeInfo_Single{Mode: signingtypes.SignMode_SIGN_MODE_DIRECT}}}
	sig := make([]byte, 64)
	for range depth {
		bits := cryptotypes.NewCompactBitArray(1)
		bits.SetIndex(0, true)
		mode = &txtypes.ModeInfo{Sum: &txtypes.ModeInfo_Multi_{Multi: &txtypes.ModeInfo_Multi{Bitarray: bits, ModeInfos: []*txtypes.ModeInfo{mode}}}}
		var err error
		sig, err = proto.Marshal(&cryptotypes.MultiSignature{Signatures: [][]byte{sig}})
		require.NoError(t, err)
	}
	return mode, sig
}

// nestedMultisigTx returns a tx with one signer that uses nestedMultisig.
func nestedMultisigTx(t *testing.T, depth int) *txtypes.Tx {
	t.Helper()
	mode, sig := nestedMultisig(t, depth)
	return &txtypes.Tx{
		Body:       &txtypes.TxBody{Memo: "memo"},
		AuthInfo:   &txtypes.AuthInfo{SignerInfos: []*txtypes.SignerInfo{{ModeInfo: mode, Sequence: 1}}, Fee: &txtypes.Fee{GasLimit: 100_000}},
		Signatures: [][]byte{sig},
	}
}

func TestMultisigDepthLimit(t *testing.T) {
	cfg := moduletestutil.MakeTestEncodingConfig()
	type sigsTx interface {
		GetSignaturesV2() ([]signingtypes.SignatureV2, error)
	}
	rawOf := func(t *testing.T, depth int) []byte {
		t.Helper()
		theTx := nestedMultisigTx(t, depth)
		body, err := proto.Marshal(theTx.Body)
		require.NoError(t, err)
		authInfo, err := proto.Marshal(theTx.AuthInfo)
		require.NoError(t, err)
		raw, err := proto.Marshal(&txtypes.TxRaw{BodyBytes: body, AuthInfoBytes: authInfo, Signatures: theTx.Signatures})
		require.NoError(t, err)
		return raw
	}
	jsonOf := func(t *testing.T, depth int) []byte {
		t.Helper()
		bz, err := codec.ProtoMarshalJSON(nestedMultisigTx(t, depth), cfg.InterfaceRegistry)
		require.NoError(t, err)
		return bz
	}

	for _, depth := range []int{1, 2, authtx.MaxMultisigDepth} {
		for name, decode := range map[string]func([]byte) (signingtypes.SignatureData, error){
			"default decoder": func(bz []byte) (signingtypes.SignatureData, error) {
				decoded, err := authtx.DefaultTxDecoder(cfg.Codec)(bz)
				if err != nil {
					return nil, err
				}
				sigs, err := decoded.(sigsTx).GetSignaturesV2()
				if err != nil {
					return nil, err
				}
				return sigs[0].Data, nil
			},
			"strict decoder": func(bz []byte) (signingtypes.SignatureData, error) {
				decoded, err := authtx.StrictTxDecoder(cfg.Codec)(bz)
				if err != nil {
					return nil, err
				}
				sigs, err := decoded.(sigsTx).GetSignaturesV2()
				if err != nil {
					return nil, err
				}
				return sigs[0].Data, nil
			},
		} {
			data, err := decode(rawOf(t, depth))
			require.NoError(t, err, "%s, depth %d", name, depth)
			for range depth {
				multi, ok := data.(*signingtypes.MultiSignatureData)
				require.True(t, ok)
				require.Len(t, multi.Signatures, 1)
				data = multi.Signatures[0]
			}
			require.IsType(t, &signingtypes.SingleSignatureData{}, data)
		}
	}

	// Depth 20 is far below the size at which decoding gets expensive.
	for _, depth := range []int{authtx.MaxMultisigDepth + 1, 20} {
		raw := rawOf(t, depth)
		_, err := authtx.DefaultTxDecoder(cfg.Codec)(raw)
		require.ErrorContains(t, err, "multisig nesting depth", "default decoder, depth %d", depth)
		_, err = authtx.StrictTxDecoder(cfg.Codec)(raw)
		require.ErrorContains(t, err, "multisig nesting depth", "strict decoder, depth %d", depth)

		// The JSON decoder does not check the depth, so GetSignaturesV2 must.
		decoded, err := authtx.DefaultJSONTxDecoder(cfg.Codec)(jsonOf(t, depth))
		require.NoError(t, err)
		require.NotPanics(t, func() { _, err = decoded.(sigsTx).GetSignaturesV2() })
		require.ErrorContains(t, err, "multisig nesting depth", "GetSignaturesV2, depth %d", depth)

		mode, sig := nestedMultisig(t, depth)
		_, err = authtx.ModeInfoAndSigToSignatureData(mode, sig)
		require.ErrorContains(t, err, "multisig nesting depth", "ModeInfoAndSigToSignatureData, depth %d", depth)
	}

	decoded, err := authtx.DefaultJSONTxDecoder(cfg.Codec)(jsonOf(t, authtx.MaxMultisigDepth))
	require.NoError(t, err)
	_, err = decoded.(sigsTx).GetSignaturesV2()
	require.NoError(t, err)
}

// TestMultisigDepthMalformedSignature checks that a signature that is not
// nested as deep as its mode info returns an error.
func TestMultisigDepthMalformedSignature(t *testing.T) {
	mode, _ := nestedMultisig(t, authtx.MaxMultisigDepth)
	_, shallow := nestedMultisig(t, 1)
	for _, sig := range [][]byte{nil, {0xff}, shallow, make([]byte, 64)} {
		var err error
		require.NotPanics(t, func() { _, err = authtx.ModeInfoAndSigToSignatureData(mode, sig) })
		require.Error(t, err)
	}
	var err error
	require.NotPanics(t, func() { _, err = authtx.ModeInfoAndSigToSignatureData(nil, nil) })
	require.Error(t, err)
}
