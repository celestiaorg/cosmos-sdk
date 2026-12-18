package ante_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
)

// TestSetPubKeyDecoratorNestedMultisig decodes txs whose signer info nests a
// multisig mode info and runs SetPubKeyDecorator on them. The decorator must
// keep accepting them, and the bytes of its signature events must stay
// linear in the size of the tx.
func TestSetPubKeyDecoratorNestedMultisig(t *testing.T) {
	suite := SetupTestSuite(t, true)
	_, _, addr := testdata.KeyTestPubAddr()
	acc := suite.accountKeeper.NewAccountWithAddress(suite.ctx, addr)
	suite.accountKeeper.SetAccount(suite.ctx, acc)

	for _, depth := range []int{1, 4, 5, 22, 40, 1000} {
		mode := &txtypes.ModeInfo{Sum: &txtypes.ModeInfo_Single_{Single: &txtypes.ModeInfo_Single{Mode: signing.SignMode_SIGN_MODE_DIRECT}}}
		sig := make([]byte, 64)
		for range depth {
			mode = &txtypes.ModeInfo{Sum: &txtypes.ModeInfo_Multi_{Multi: &txtypes.ModeInfo_Multi{
				Bitarray:  &cryptotypes.CompactBitArray{ExtraBitsStored: 1, Elems: []byte{0x80}},
				ModeInfos: []*txtypes.ModeInfo{mode},
			}}}
			var err error
			sig, err = (&cryptotypes.MultiSignature{Signatures: [][]byte{sig}}).Marshal()
			require.NoError(t, err)
		}
		msgAny, err := codectypes.NewAnyWithValue(testdata.NewTestMsg(addr))
		require.NoError(t, err)
		body, err := (&txtypes.TxBody{Messages: []*codectypes.Any{msgAny}}).Marshal()
		require.NoError(t, err)
		auth, err := (&txtypes.AuthInfo{
			SignerInfos: []*txtypes.SignerInfo{{ModeInfo: mode, Sequence: 0}},
			Fee:         &txtypes.Fee{GasLimit: 200000},
		}).Marshal()
		require.NoError(t, err)
		raw, err := (&txtypes.TxRaw{BodyBytes: body, AuthInfoBytes: auth, Signatures: [][]byte{sig}}).Marshal()
		require.NoError(t, err)

		decoded, err := suite.clientCtx.TxConfig.TxDecoder()(raw)
		require.NoError(t, err, "depth %d", depth)

		decorator := sdk.ChainAnteDecorators(ante.NewSetPubKeyDecorator(suite.accountKeeper))
		ctx, err := decorator(suite.ctx.WithEventManager(sdk.NewEventManager()), decoded, false)
		require.NoError(t, err, "depth %d", depth)

		signatures, eventBytes := 0, 0
		for _, ev := range ctx.EventManager().Events() {
			for _, attr := range ev.Attributes {
				if attr.Key == sdk.AttributeKeySignature {
					signatures++
					eventBytes += len(attr.Value)
				}
			}
		}
		if depth <= 4 {
			require.Equal(t, depth+1, signatures, "depth %d", depth)
		} else {
			require.Zero(t, signatures, "depth %d", depth)
		}
		require.LessOrEqual(t, eventBytes, 10*len(raw), "depth %d", depth)
	}
}
