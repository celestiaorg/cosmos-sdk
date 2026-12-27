package ante_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	storetypes "cosmossdk.io/store/types"

	cmtmldsa65 "github.com/cometbft/cometbft/crypto/mldsa65"

	"github.com/cosmos/cosmos-sdk/codec/legacy"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256r1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	"github.com/cosmos/cosmos-sdk/x/auth/migrations/legacytx"
)

func TestValidateBasic(t *testing.T) {
	suite := SetupTestSuite(t, true)
	suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()

	// keys and addresses
	priv1, _, addr1 := testdata.KeyTestPubAddr()

	// msg and signatures
	msg := testdata.NewTestMsg(addr1)
	feeAmount := testdata.NewTestFeeAmount()
	gasLimit := testdata.NewTestGasLimit()
	require.NoError(t, suite.txBuilder.SetMsgs(msg))
	suite.txBuilder.SetFeeAmount(feeAmount)
	suite.txBuilder.SetGasLimit(gasLimit)

	privs, accNums, accSeqs := []cryptotypes.PrivKey{}, []uint64{}, []uint64{}
	invalidTx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	vbd := ante.NewValidateBasicDecorator()
	antehandler := sdk.ChainAnteDecorators(vbd)
	_, err = antehandler(suite.ctx, invalidTx, false)

	require.ErrorIs(t, err, sdkerrors.ErrNoSignatures, "Did not error on invalid tx")

	privs, accNums, accSeqs = []cryptotypes.PrivKey{priv1}, []uint64{0}, []uint64{0}
	validTx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	_, err = antehandler(suite.ctx, validTx, false)
	require.Nil(t, err, "ValidateBasicDecorator returned error on valid tx. err: %v", err)

	// test decorator skips on recheck
	suite.ctx = suite.ctx.WithIsReCheckTx(true)

	// decorator should skip processing invalidTx on recheck and thus return nil-error
	_, err = antehandler(suite.ctx, invalidTx, false)

	require.Nil(t, err, "ValidateBasicDecorator ran on ReCheck")
}

func TestValidateMemo(t *testing.T) {
	suite := SetupTestSuite(t, true)
	suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()

	// keys and addresses
	priv1, _, addr1 := testdata.KeyTestPubAddr()

	// msg and signatures
	msg := testdata.NewTestMsg(addr1)
	feeAmount := testdata.NewTestFeeAmount()
	gasLimit := testdata.NewTestGasLimit()
	require.NoError(t, suite.txBuilder.SetMsgs(msg))
	suite.txBuilder.SetFeeAmount(feeAmount)
	suite.txBuilder.SetGasLimit(gasLimit)

	privs, accNums, accSeqs := []cryptotypes.PrivKey{priv1}, []uint64{0}, []uint64{0}
	suite.txBuilder.SetMemo(strings.Repeat("01234567890", 500))
	invalidTx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	// require that long memos get rejected
	vmd := ante.NewValidateMemoDecorator(suite.accountKeeper)
	antehandler := sdk.ChainAnteDecorators(vmd)
	_, err = antehandler(suite.ctx, invalidTx, false)

	require.ErrorIs(t, err, sdkerrors.ErrMemoTooLarge, "Did not error on tx with high memo")

	suite.txBuilder.SetMemo(strings.Repeat("01234567890", 10))
	validTx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)

	// require small memos pass ValidateMemo Decorator
	_, err = antehandler(suite.ctx, validTx, false)
	require.Nil(t, err, "ValidateBasicDecorator returned error on valid tx. err: %v", err)
}

func TestConsumeGasForTxSize(t *testing.T) {
	suite := SetupTestSuite(t, true)

	// keys and addresses
	priv1, _, addr1 := testdata.KeyTestPubAddr()

	// msg and signatures
	msg := testdata.NewTestMsg(addr1)
	feeAmount := testdata.NewTestFeeAmount()
	gasLimit := testdata.NewTestGasLimit()

	cgtsd := ante.NewConsumeGasForTxSizeDecorator(suite.accountKeeper)
	antehandler := sdk.ChainAnteDecorators(cgtsd)

	testCases := []struct {
		name  string
		sigV2 signing.SignatureV2
	}{
		{"SingleSignatureData", signing.SignatureV2{PubKey: priv1.PubKey()}},
		{"MultiSignatureData", signing.SignatureV2{PubKey: priv1.PubKey(), Data: multisig.NewMultisig(2)}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()
			require.NoError(t, suite.txBuilder.SetMsgs(msg))
			suite.txBuilder.SetFeeAmount(feeAmount)
			suite.txBuilder.SetGasLimit(gasLimit)
			suite.txBuilder.SetMemo(strings.Repeat("01234567890", 10))

			privs, accNums, accSeqs := []cryptotypes.PrivKey{priv1}, []uint64{0}, []uint64{0}
			tx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
			require.NoError(t, err)

			txBytes, err := suite.clientCtx.TxConfig.TxJSONEncoder()(tx)
			require.Nil(t, err, "Cannot marshal tx: %v", err)

			params := suite.accountKeeper.GetParams(suite.ctx)
			expectedGas := storetypes.Gas(len(txBytes)) * params.TxSizeCostPerByte

			// Set suite.ctx with TxBytes manually
			suite.ctx = suite.ctx.WithTxBytes(txBytes)

			// track how much gas is necessary to retrieve parameters
			beforeGas := suite.ctx.GasMeter().GasConsumed()
			suite.accountKeeper.GetParams(suite.ctx)
			afterGas := suite.ctx.GasMeter().GasConsumed()
			expectedGas += afterGas - beforeGas

			beforeGas = suite.ctx.GasMeter().GasConsumed()
			suite.ctx, err = antehandler(suite.ctx, tx, false)
			require.Nil(t, err, "ConsumeTxSizeGasDecorator returned error: %v", err)

			// require that decorator consumes expected amount of gas
			consumedGas := suite.ctx.GasMeter().GasConsumed() - beforeGas
			require.Equal(t, expectedGas, consumedGas, "Decorator did not consume the correct amount of gas")

			// simulation must not underestimate gas of this decorator even with nil signatures
			txBuilder, err := suite.clientCtx.TxConfig.WrapTxBuilder(tx)
			require.NoError(t, err)
			require.NoError(t, txBuilder.SetSignatures(tc.sigV2))
			tx = txBuilder.GetTx()

			simTxBytes, err := suite.clientCtx.TxConfig.TxJSONEncoder()(tx)
			require.Nil(t, err, "Cannot marshal tx: %v", err)
			// require that simulated tx is smaller than tx with signatures
			require.True(t, len(simTxBytes) < len(txBytes), "simulated tx still has signatures")

			// Set suite.ctx with smaller simulated TxBytes manually
			suite.ctx = suite.ctx.WithTxBytes(simTxBytes)

			beforeSimGas := suite.ctx.GasMeter().GasConsumed()

			// run antehandler with simulate=true
			suite.ctx, err = antehandler(suite.ctx, tx, true)
			consumedSimGas := suite.ctx.GasMeter().GasConsumed() - beforeSimGas

			// require that antehandler passes and does not underestimate decorator cost
			require.Nil(t, err, "ConsumeTxSizeGasDecorator returned error: %v", err)
			require.True(t, consumedSimGas >= expectedGas, "Simulate mode underestimates gas on AnteDecorator. Simulated cost: %d, expected cost: %d", consumedSimGas, expectedGas)
		})
	}
}

// TestConsumeGasForTxSizeMlDsa65 checks that simulation does not underestimate
// the size gas of an ML-DSA-65 signature, which is much larger than a
// secp256k1 signature.
func TestConsumeGasForTxSizeMlDsa65(t *testing.T) {
	testCases := []struct {
		name string
		// pubKeyOnChain stores the pubkey on the account before simulation.
		pubKeyOnChain bool
	}{
		{"pubkey in signer info", false},
		{"pubkey on account", true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			suite := SetupTestSuite(t, true)
			priv, err := mldsa65.GenPrivKey()
			require.NoError(t, err)
			addr := sdk.AccAddress(priv.PubKey().Address())

			cgtsd := ante.NewConsumeGasForTxSizeDecorator(suite.accountKeeper)
			antehandler := sdk.ChainAnteDecorators(cgtsd)

			suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()
			require.NoError(t, suite.txBuilder.SetMsgs(testdata.NewTestMsg(addr)))
			suite.txBuilder.SetFeeAmount(testdata.NewTestFeeAmount())
			suite.txBuilder.SetGasLimit(testdata.NewTestGasLimit())

			tx, err := suite.CreateTestTx(suite.ctx, []cryptotypes.PrivKey{&priv}, []uint64{0}, []uint64{0}, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
			require.NoError(t, err)
			txBytes, err := suite.clientCtx.TxConfig.TxEncoder()(tx)
			require.NoError(t, err)

			params := suite.accountKeeper.GetParams(suite.ctx)
			expectedGas := storetypes.Gas(len(txBytes)) * params.TxSizeCostPerByte

			simSig := signing.SignatureV2{PubKey: priv.PubKey(), Data: &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT}}
			if tc.pubKeyOnChain {
				acc := suite.accountKeeper.NewAccountWithAddress(suite.ctx, addr)
				require.NoError(t, acc.SetPubKey(priv.PubKey()))
				suite.accountKeeper.SetAccount(suite.ctx, acc)
				simSig.PubKey = nil
			}
			txBuilder, err := suite.clientCtx.TxConfig.WrapTxBuilder(tx)
			require.NoError(t, err)
			require.NoError(t, txBuilder.SetSignatures(simSig))
			simTx := txBuilder.GetTx()
			simTxBytes, err := suite.clientCtx.TxConfig.TxEncoder()(simTx)
			require.NoError(t, err)
			require.Less(t, len(simTxBytes), len(txBytes))

			ctx := suite.ctx.WithTxBytes(simTxBytes)
			before := ctx.GasMeter().GasConsumed()
			ctx, err = antehandler(ctx, simTx, true)
			require.NoError(t, err)
			consumedSimGas := ctx.GasMeter().GasConsumed() - before
			require.GreaterOrEqual(t, consumedSimGas, expectedGas, "simulation underestimates ML-DSA-65 tx size gas")
		})
	}
}

// TestConsumeGasForTxSizeHybridMultisig checks that simulation charges a hybrid
// multisig the same way as any multisig: a 64-byte placeholder signature times
// TxSigLimit. The pubkey in that placeholder already covers the ML-DSA-65
// signature, so a larger placeholder would only overcharge.
func TestConsumeGasForTxSizeHybridMultisig(t *testing.T) {
	suite := SetupTestSuite(t, true)
	mlPriv, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	secpPub := secp256k1.GenPrivKey().PubKey()
	hybrid := kmultisig.NewLegacyAminoPubKey(2, []cryptotypes.PubKey{secpPub, mlPriv.PubKey()})
	addr := sdk.AccAddress(hybrid.Address())

	acc := suite.accountKeeper.NewAccountWithAddress(suite.ctx, addr)
	require.NoError(t, acc.SetPubKey(hybrid))
	suite.accountKeeper.SetAccount(suite.ctx, acc)

	suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()
	require.NoError(t, suite.txBuilder.SetMsgs(testdata.NewTestMsg(addr)))
	suite.txBuilder.SetFeeAmount(testdata.NewTestFeeAmount())
	suite.txBuilder.SetGasLimit(testdata.NewTestGasLimit())
	require.NoError(t, suite.txBuilder.SetSignatures(signing.SignatureV2{
		Data: &signing.MultiSignatureData{},
	}))
	simTx := suite.txBuilder.GetTx()
	simTxBytes, err := suite.clientCtx.TxConfig.TxEncoder()(simTx)
	require.NoError(t, err)

	params := suite.accountKeeper.GetParams(suite.ctx)
	placeholder := legacy.Cdc.MustMarshal(legacytx.StdSignature{ //nolint:staticcheck // SA1019: matches the decorator
		Signature: make([]byte, 64),
		PubKey:    hybrid,
	})
	expectedGas := params.TxSizeCostPerByte * (storetypes.Gas(len(simTxBytes)) + storetypes.Gas(len(placeholder)+6)*params.TxSigLimit)

	// The estimate must still cover the real signatures and pubkey.
	realSigBytes := cmtmldsa65.SignatureSize + 64 + len(legacy.Cdc.MustMarshal(hybrid))
	require.Greater(t, expectedGas-params.TxSizeCostPerByte*storetypes.Gas(len(simTxBytes)), params.TxSizeCostPerByte*storetypes.Gas(realSigBytes))

	antehandler := sdk.ChainAnteDecorators(ante.NewConsumeGasForTxSizeDecorator(suite.accountKeeper))
	// Zero store gas so that only the tx size charge is measured.
	ctx := suite.ctx.WithTxBytes(simTxBytes).WithKVGasConfig(storetypes.GasConfig{})
	before := ctx.GasMeter().GasConsumed()
	ctx, err = antehandler(ctx, simTx, true)
	require.NoError(t, err)
	require.Equal(t, expectedGas, ctx.GasMeter().GasConsumed()-before)
}

// TestConsumeGasForTxSizeNonAminoPubKey checks that simulation does not panic
// when the pubkey in the signer info has no amino registration (secp256r1).
// It must charge the same gas as for the placeholder secp256k1 pubkey.
func TestConsumeGasForTxSizeNonAminoPubKey(t *testing.T) {
	suite := SetupTestSuite(t, true)
	priv, err := secp256r1.GenPrivKey()
	require.NoError(t, err)
	addr := sdk.AccAddress(priv.PubKey().Address())

	simTxBytesFor := func(pubKey cryptotypes.PubKey) (sdk.Tx, []byte) {
		txBuilder := suite.clientCtx.TxConfig.NewTxBuilder()
		require.NoError(t, txBuilder.SetMsgs(testdata.NewTestMsg(addr)))
		txBuilder.SetFeeAmount(testdata.NewTestFeeAmount())
		txBuilder.SetGasLimit(testdata.NewTestGasLimit())
		require.NoError(t, txBuilder.SetSignatures(signing.SignatureV2{
			PubKey: pubKey,
			Data:   &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT},
		}))
		simTx := txBuilder.GetTx()
		simTxBytes, err := suite.clientCtx.TxConfig.TxEncoder()(simTx)
		require.NoError(t, err)
		return simTx, simTxBytes
	}
	simTx, simTxBytes := simTxBytesFor(priv.PubKey())

	params := suite.accountKeeper.GetParams(suite.ctx)
	placeholder := legacy.Cdc.MustMarshal(legacytx.StdSignature{ //nolint:staticcheck // SA1019: matches the decorator
		Signature: make([]byte, 64),
		PubKey:    secp256k1.GenPrivKey().PubKey(),
	})
	expectedGas := params.TxSizeCostPerByte * storetypes.Gas(len(simTxBytes)+len(placeholder)+6)

	antehandler := sdk.ChainAnteDecorators(ante.NewConsumeGasForTxSizeDecorator(suite.accountKeeper))
	// Zero store gas so that only the tx size charge is measured.
	ctx := suite.ctx.WithTxBytes(simTxBytes).WithKVGasConfig(storetypes.GasConfig{})
	before := ctx.GasMeter().GasConsumed()
	require.NotPanics(t, func() { ctx, err = antehandler(ctx, simTx, true) })
	require.NoError(t, err)
	require.Equal(t, expectedGas, ctx.GasMeter().GasConsumed()-before)
}

func TestTxHeightTimeoutDecorator(t *testing.T) {
	suite := SetupTestSuite(t, true)

	antehandler := sdk.ChainAnteDecorators(ante.NewTxTimeoutHeightDecorator())

	// keys and addresses
	priv1, _, addr1 := testdata.KeyTestPubAddr()

	// msg and signatures
	msg := testdata.NewTestMsg(addr1)
	feeAmount := testdata.NewTestFeeAmount()
	gasLimit := testdata.NewTestGasLimit()

	testCases := []struct {
		name         string
		timeout      uint64
		height       int64
		expectedErr  error
		checkTx      bool
		initialBlock bool
	}{
		{"default value", 0, 10, nil, false, false},
		{"no timeout (greater height)", 15, 10, nil, false, false},
		{"no timeout (same height)", 10, 10, nil, false, false},
		{"timeout (smaller height)", 9, 10, sdkerrors.ErrTxTimeoutHeight, false, false},
		{"no timeout during CheckTx (greater height)", 11, 10, nil, true, false},
		{"timeout during CheckTx (same height)", 10, 10, sdkerrors.ErrTxTimeoutHeight, true, false},
		{"no timeout during initial block CheckTx (same height)", 10, 10, nil, true, true},
		{"timeout during initial block CheckTx (smaller height)", 9, 10, sdkerrors.ErrTxTimeoutHeight, true, true},
		{"no timeout outside CheckTx with initial block flag (same height)", 10, 10, nil, false, true},
	}

	for _, tc := range testCases {
		tc := tc

		t.Run(tc.name, func(t *testing.T) {
			suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()

			require.NoError(t, suite.txBuilder.SetMsgs(msg))

			suite.txBuilder.SetFeeAmount(feeAmount)
			suite.txBuilder.SetGasLimit(gasLimit)
			suite.txBuilder.SetMemo(strings.Repeat("01234567890", 10))
			suite.txBuilder.SetTimeoutHeight(tc.timeout)

			privs, accNums, accSeqs := []cryptotypes.PrivKey{priv1}, []uint64{0}, []uint64{0}
			tx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
			require.NoError(t, err)

			ctx := suite.ctx.WithBlockHeight(tc.height).WithIsCheckTx(tc.checkTx).WithIsInitialBlock(tc.initialBlock)
			_, err = antehandler(ctx, tx, true)
			require.ErrorIs(t, err, tc.expectedErr)
		})
	}
}
