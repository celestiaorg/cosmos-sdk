package ante_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	errorsmod "cosmossdk.io/errors"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256r1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

// sigChain returns the signature decorators in the order the default ante
// handler runs them, with the given SetPubKey and SigGasConsume decorators.
func sigChain(suite *AnteTestSuite, setPubKey, sigGas sdk.AnteDecorator) sdk.AnteHandler {
	return sdk.ChainAnteDecorators(
		setPubKey,
		ante.NewValidateSigCountDecorator(suite.accountKeeper),
		sigGas,
		ante.NewSigVerificationDecorator(suite.accountKeeper, suite.encCfg.TxConfig.SignModeHandler()),
		ante.NewIncrementSequenceDecorator(suite.accountKeeper),
	)
}

func legacySigChain(suite *AnteTestSuite) sdk.AnteHandler {
	return sigChain(suite,
		ante.NewLegacySetPubKeyDecorator(suite.accountKeeper),
		ante.NewLegacySigGasConsumeDecorator(suite.accountKeeper, ante.DefaultSigVerificationGasConsumer))
}

func currentSigChain(suite *AnteTestSuite) sdk.AnteHandler {
	return sigChain(suite,
		ante.NewSetPubKeyDecorator(suite.accountKeeper),
		ante.NewSigGasConsumeDecorator(suite.accountKeeper, ante.DefaultSigVerificationGasConsumer))
}

// sigOutcome is everything a run of the signature decorators can affect.
type sigOutcome struct {
	err       string
	codespace string
	code      uint32
	gas       storetypes.Gas
	events    sdk.Events
	accounts  []sdk.AccountI
}

// runSigChain runs handler on tx in a branch of suite.ctx and records the
// outcome, including the accounts at addrs afterwards.
func runSigChain(suite *AnteTestSuite, handler sdk.AnteHandler, tx sdk.Tx, simulate bool, addrs []sdk.AccAddress) sigOutcome {
	ctx, _ := suite.ctx.CacheContext()
	ctx = ctx.WithGasMeter(storetypes.NewGasMeter(1_000_000)).WithEventManager(sdk.NewEventManager())
	err := func() (err error) {
		// baseapp turns a panic in the ante handler into an error.
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("panic: %v", r)
			}
		}()
		_, err = handler(ctx, tx, simulate)
		return err
	}()

	out := sigOutcome{gas: ctx.GasMeter().GasConsumed(), events: ctx.EventManager().Events()}
	if err != nil {
		out.err = err.Error()
		out.codespace, out.code, _ = errorsmod.ABCIInfo(err, false)
	}
	for _, addr := range addrs {
		out.accounts = append(out.accounts, suite.accountKeeper.GetAccount(ctx, addr))
	}
	return out
}

// signedTx returns a tx with one TestMsg per address in signers, signed by
// privs with the given account numbers and sequences.
func signedTx(t *testing.T, suite *AnteTestSuite, signers []sdk.AccAddress, privs []cryptotypes.PrivKey, accNums, accSeqs []uint64) authsigning.Tx {
	t.Helper()
	suite.txBuilder = suite.clientCtx.TxConfig.NewTxBuilder()
	msgs := make([]sdk.Msg, len(signers))
	for i, signer := range signers {
		msgs[i] = testdata.NewTestMsg(signer)
	}
	require.NoError(t, suite.txBuilder.SetMsgs(msgs...))
	suite.txBuilder.SetFeeAmount(testdata.NewTestFeeAmount())
	suite.txBuilder.SetGasLimit(testdata.NewTestGasLimit())
	tx, err := suite.CreateTestTx(suite.ctx, privs, accNums, accSeqs, suite.ctx.ChainID(), signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)
	return tx
}

// addAccount stores an account at the address of priv's public key, with that
// key set when withPubKey is true.
func addAccount(t *testing.T, suite *AnteTestSuite, priv cryptotypes.PrivKey, accNum uint64, withPubKey bool) sdk.AccAddress {
	t.Helper()
	addr := sdk.AccAddress(priv.PubKey().Address())
	acc := suite.accountKeeper.NewAccountWithAddress(suite.ctx, addr)
	require.NoError(t, acc.SetAccountNumber(accNum))
	if withPubKey {
		require.NoError(t, acc.SetPubKey(priv.PubKey()))
	}
	suite.accountKeeper.SetAccount(suite.ctx, acc)
	return addr
}

// TestSigDecoratorsUnchangedWithoutKeyChange runs the current and the
// v0.53.9 signature decorators on the same txs from accounts that never
// changed their key, and requires the same outcome: result, error, gas,
// events and account state.
func TestSigDecoratorsUnchangedWithoutKeyChange(t *testing.T) {
	r1Priv, err := secp256r1.GenPrivKey()
	require.NoError(t, err)

	testCases := []struct {
		name     string
		simulate bool
		recheck  bool
		// setup stores accounts and returns a tx and the addresses to compare.
		setup   func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress)
		expPass bool
	}{
		{
			name: "secp256k1 account without a public key",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv := secp256k1.GenPrivKey()
				addr := addAccount(t, suite, priv, 7, false)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{priv}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
			expPass: true,
		},
		{
			name: "secp256k1 account with its public key",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv := secp256k1.GenPrivKey()
				addr := addAccount(t, suite, priv, 7, true)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{priv}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
			expPass: true,
		},
		{
			name: "secp256r1 account",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				addr := addAccount(t, suite, r1Priv, 7, false)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{r1Priv}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
			expPass: true,
		},
		{
			name: "two signers",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv1, priv2 := secp256k1.GenPrivKey(), secp256k1.GenPrivKey()
				addr1 := addAccount(t, suite, priv1, 7, true)
				addr2 := addAccount(t, suite, priv2, 8, false)
				addrs := []sdk.AccAddress{addr1, addr2}
				return signedTx(t, suite, addrs, []cryptotypes.PrivKey{priv1, priv2}, []uint64{7, 8}, []uint64{0, 0}), addrs
			},
			expPass: true,
		},
		{
			name: "another key for an account with a public key",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				addr := addAccount(t, suite, secp256k1.GenPrivKey(), 7, true)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{secp256k1.GenPrivKey()}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
		},
		{
			name: "another key for an account without a public key",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				addr := addAccount(t, suite, secp256k1.GenPrivKey(), 7, false)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{secp256k1.GenPrivKey()}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
		},
		{
			name: "another key for a missing account",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				addr := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{secp256k1.GenPrivKey()}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
		},
		{
			name: "another key for the second of two signers",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv1 := secp256k1.GenPrivKey()
				addr1 := addAccount(t, suite, priv1, 7, true)
				addr2 := addAccount(t, suite, secp256k1.GenPrivKey(), 8, true)
				addrs := []sdk.AccAddress{addr1, addr2}
				return signedTx(t, suite, addrs, []cryptotypes.PrivKey{priv1, secp256k1.GenPrivKey()}, []uint64{7, 8}, []uint64{0, 0}), addrs
			},
		},
		{
			name: "own key for a missing account",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv := secp256k1.GenPrivKey()
				addr := sdk.AccAddress(priv.PubKey().Address())
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{priv}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
		},
		{
			name: "ed25519 account",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv := ed25519.GenPrivKey()
				addr := addAccount(t, suite, priv, 7, false)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{priv}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
		},
		{
			name: "no public key in the tx for an account with its public key",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv := secp256k1.GenPrivKey()
				addr := addAccount(t, suite, priv, 7, true)
				return withoutPubKeys(t, suite, signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{priv}, []uint64{7}, []uint64{0})), []sdk.AccAddress{addr}
			},
			// Passes SetPubKey, then signature verification panics on the
			// missing key, as it did before.
		},
		{
			name: "no public key in the tx for an account without one",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv := secp256k1.GenPrivKey()
				addr := addAccount(t, suite, priv, 7, false)
				return withoutPubKeys(t, suite, signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{priv}, []uint64{7}, []uint64{0})), []sdk.AccAddress{addr}
			},
		},
		{
			name: "wrong sequence",
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv := secp256k1.GenPrivKey()
				addr := addAccount(t, suite, priv, 7, true)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{priv}, []uint64{7}, []uint64{3}), []sdk.AccAddress{addr}
			},
		},
		{
			name:     "simulate another key for an account without a public key",
			simulate: true,
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				addr := addAccount(t, suite, secp256k1.GenPrivKey(), 7, false)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{secp256k1.GenPrivKey()}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
			expPass: true,
		},
		{
			name:     "simulate ed25519 account",
			simulate: true,
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				priv := ed25519.GenPrivKey()
				addr := addAccount(t, suite, priv, 7, false)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{priv}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
		},
		{
			name:    "recheck another key for an account with a public key",
			recheck: true,
			setup: func(t *testing.T, suite *AnteTestSuite) (sdk.Tx, []sdk.AccAddress) {
				addr := addAccount(t, suite, secp256k1.GenPrivKey(), 7, true)
				return signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{secp256k1.GenPrivKey()}, []uint64{7}, []uint64{0}), []sdk.AccAddress{addr}
			},
		},
	}

	for _, tc := range testCases {
		for _, checkTx := range []bool{true, false} {
			suite := SetupTestSuite(t, checkTx)
			suite.ctx = suite.ctx.WithIsReCheckTx(tc.recheck)
			tx, addrs := tc.setup(t, suite)

			legacy := runSigChain(suite, legacySigChain(suite), tx, tc.simulate, addrs)
			current := runSigChain(suite, currentSigChain(suite), tx, tc.simulate, addrs)

			require.Equal(t, legacy, current, "%s (checkTx=%t)", tc.name, checkTx)
			require.Equal(t, tc.expPass, current.err == "", "%s (checkTx=%t): %s", tc.name, checkTx, current.err)
		}
	}
}

// changeKey sets newPriv's public key on the account at addr, as
// MsgChangePubKey does.
func changeKey(t *testing.T, suite *AnteTestSuite, addr sdk.AccAddress, newPriv cryptotypes.PrivKey) {
	t.Helper()
	acc := suite.accountKeeper.GetAccount(suite.ctx, addr)
	require.NoError(t, acc.SetPubKey(newPriv.PubKey()))
	suite.accountKeeper.SetAccount(suite.ctx, acc)
}

func TestSigDecoratorsAfterKeyChange(t *testing.T) {
	for _, checkTx := range []bool{true, false} {
		t.Run("new secp256k1 key signs at the cost of an unchanged account", func(t *testing.T) {
			suite := SetupTestSuite(t, checkTx)
			oldPriv, newPriv := secp256k1.GenPrivKey(), secp256k1.GenPrivKey()
			addr := addAccount(t, suite, oldPriv, 7, true)
			changeKey(t, suite, addr, newPriv)
			tx := signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{newPriv}, []uint64{7}, []uint64{0})

			got := runSigChain(suite, currentSigChain(suite), tx, false, []sdk.AccAddress{addr})
			require.Empty(t, got.err)
			require.Equal(t, uint64(1), got.accounts[0].GetSequence())
			require.True(t, newPriv.PubKey().Equals(got.accounts[0].GetPubKey()))

			// The same tx from an account that never changed its key.
			fresh := SetupTestSuite(t, checkTx)
			unchanged := addAccount(t, fresh, newPriv, 7, true)
			want := runSigChain(fresh, currentSigChain(fresh), signedTx(t, fresh, []sdk.AccAddress{unchanged}, []cryptotypes.PrivKey{newPriv}, []uint64{7}, []uint64{0}), false, nil)
			require.Empty(t, want.err)
			require.Equal(t, want.gas, got.gas)

			// The v0.53.9 decorators reject it.
			legacy := runSigChain(suite, legacySigChain(suite), tx, false, nil)
			require.Contains(t, legacy.err, "pubKey does not match signer address")
		})

		t.Run("old key is rejected, also on recheck", func(t *testing.T) {
			suite := SetupTestSuite(t, checkTx)
			oldPriv, newPriv := secp256k1.GenPrivKey(), secp256k1.GenPrivKey()
			addr := addAccount(t, suite, oldPriv, 7, true)
			// Signed and admitted before the key changed.
			tx := signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{oldPriv}, []uint64{7}, []uint64{0})
			require.Empty(t, runSigChain(suite, currentSigChain(suite), tx, false, nil).err)
			changeKey(t, suite, addr, newPriv)

			for _, recheck := range []bool{false, true} {
				suite.ctx = suite.ctx.WithIsReCheckTx(recheck)
				got := runSigChain(suite, currentSigChain(suite), tx, false, []sdk.AccAddress{addr})
				require.Contains(t, got.err, "pubKey is not the current public key", "recheck=%t", recheck)
				require.Equal(t, uint64(0), got.accounts[0].GetSequence())
			}
		})

		t.Run("another key is rejected", func(t *testing.T) {
			suite := SetupTestSuite(t, checkTx)
			addr := addAccount(t, suite, secp256k1.GenPrivKey(), 7, true)
			changeKey(t, suite, addr, secp256k1.GenPrivKey())
			tx := signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{secp256k1.GenPrivKey()}, []uint64{7}, []uint64{0})

			got := runSigChain(suite, currentSigChain(suite), tx, false, nil)
			require.Contains(t, got.err, "pubKey does not match signer address")
		})

		t.Run("new ed25519 key signs", func(t *testing.T) {
			suite := SetupTestSuite(t, checkTx)
			newPriv := ed25519.GenPrivKey()
			addr := addAccount(t, suite, secp256k1.GenPrivKey(), 7, true)
			changeKey(t, suite, addr, newPriv)
			tx := signedTx(t, suite, []sdk.AccAddress{addr}, []cryptotypes.PrivKey{newPriv}, []uint64{7}, []uint64{0})

			got := runSigChain(suite, currentSigChain(suite), tx, false, []sdk.AccAddress{addr})
			require.Empty(t, got.err)
			require.Equal(t, uint64(1), got.accounts[0].GetSequence())

			// The ed25519 verification cost is charged.
			params := types.DefaultParams()
			params.SigVerifyCostED25519 += 1000
			require.NoError(t, suite.accountKeeper.Params.Set(suite.ctx, params))
			pricier := runSigChain(suite, currentSigChain(suite), tx, false, nil)
			require.Empty(t, pricier.err)
			require.Equal(t, got.gas+1000, pricier.gas)
		})
	}
}

// withoutPubKeys returns tx with the public keys removed from its signer
// infos, as a client may send once the account has its key stored.
func withoutPubKeys(t *testing.T, suite *AnteTestSuite, tx authsigning.Tx) sdk.Tx {
	t.Helper()
	sigs, err := tx.GetSignaturesV2()
	require.NoError(t, err)
	for i := range sigs {
		sigs[i].PubKey = nil
	}
	builder, err := suite.clientCtx.TxConfig.WrapTxBuilder(tx)
	require.NoError(t, err)
	require.NoError(t, builder.SetSignatures(sigs...))
	return builder.GetTx()
}
