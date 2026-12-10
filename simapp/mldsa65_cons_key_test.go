package simapp

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtmldsa65 "github.com/cometbft/cometbft/crypto/mldsa65"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/testutil/mock"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// setupWithPubKeyTypes starts a one-validator simapp whose consensus params
// allow the given validator key types, and returns a funded account key.
func setupWithPubKeyTypes(t *testing.T, pubKeyTypes []string) (*SimApp, *secp256k1.PrivKey) {
	t.Helper()

	pv := mock.NewPV()
	pvPub, err := pv.GetPubKey()
	require.NoError(t, err)
	valSet := cmttypes.NewValidatorSet([]*cmttypes.Validator{cmttypes.NewValidator(pvPub, 1)})

	priv := secp256k1.GenPrivKey()
	acc := authtypes.NewBaseAccount(priv.PubKey().Address().Bytes(), priv.PubKey(), 0, 0)
	balance := banktypes.Balance{
		Address: acc.GetAddress().String(),
		Coins:   sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, sdkmath.NewInt(100000000000000))),
	}

	app, genesisState := setup(true, 5)
	genesisState, err = simtestutil.GenesisStateWithValSet(app.AppCodec(), genesisState, valSet, []authtypes.GenesisAccount{acc}, balance)
	require.NoError(t, err)
	stateBytes, err := json.Marshal(genesisState)
	require.NoError(t, err)

	cp := *simtestutil.DefaultConsensusParams
	cp.Validator = &cmtproto.ValidatorParams{PubKeyTypes: pubKeyTypes}
	_, err = app.InitChain(&abci.RequestInitChain{
		ConsensusParams: &cp,
		AppStateBytes:   stateBytes,
	})
	require.NoError(t, err)
	_, err = app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1})
	require.NoError(t, err)
	_, err = app.Commit()
	require.NoError(t, err)

	return app, priv
}

// deliverCreateValidator signs a MsgCreateValidator carrying pubkey, encodes
// it, and runs the bytes through CheckTx and FinalizeBlock.
func deliverCreateValidator(t *testing.T, app *SimApp, priv *secp256k1.PrivKey, pubkey *codectypes.Any) (*abci.ExecTxResult, []abci.ValidatorUpdate) {
	t.Helper()

	addr := sdk.AccAddress(priv.PubKey().Address())
	account := app.AccountKeeper.GetAccount(app.NewContext(true), addr)
	msg := &stakingtypes.MsgCreateValidator{
		Description:       stakingtypes.Description{Moniker: "pq"},
		Commission:        stakingtypes.CommissionRates{Rate: sdkmath.LegacyNewDecWithPrec(5, 1), MaxRate: sdkmath.LegacyNewDecWithPrec(5, 1), MaxChangeRate: sdkmath.LegacyZeroDec()},
		MinSelfDelegation: sdkmath.OneInt(),
		ValidatorAddress:  sdk.ValAddress(addr).String(),
		Pubkey:            pubkey,
		Value:             sdk.NewCoin(sdk.DefaultBondDenom, sdk.DefaultPowerReduction.MulRaw(5)),
	}

	txCfg := app.TxConfig()
	tx, err := simtestutil.GenSignedMockTx(
		rand.New(rand.NewSource(1)), txCfg, []sdk.Msg{msg},
		sdk.NewCoins(sdk.NewInt64Coin(sdk.DefaultBondDenom, 0)), simtestutil.DefaultGenTxGas,
		"", []uint64{account.GetAccountNumber()}, []uint64{account.GetSequence()}, priv,
	)
	require.NoError(t, err)
	txBytes, err := txCfg.TxEncoder()(tx)
	require.NoError(t, err)

	// The decoder must hand back the key bytes untouched, whatever their length.
	decoded, err := txCfg.TxDecoder()(txBytes)
	require.NoError(t, err)
	require.True(t, bytes.Equal(pubkey.Value, decoded.GetMsgs()[0].(*stakingtypes.MsgCreateValidator).Pubkey.Value))

	_, err = app.CheckTx(&abci.RequestCheckTx{Tx: txBytes, Type: abci.CheckTxType_New})
	require.NoError(t, err)

	res, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: app.LastBlockHeight() + 1, Txs: [][]byte{txBytes}})
	require.NoError(t, err)
	require.Len(t, res.TxResults, 1)
	_, err = app.Commit()
	require.NoError(t, err)
	return res.TxResults[0], res.ValidatorUpdates
}

func mldsa65Any(t *testing.T, key []byte) *codectypes.Any {
	t.Helper()
	pkAny, err := codectypes.NewAnyWithValue(&mldsa65.PubKey{Key: key})
	require.NoError(t, err)
	return pkAny
}

// TestCreateValidatorMalformedMlDsa65Key sends ML-DSA keys of the wrong length
// through the real decoder, CheckTx and FinalizeBlock. Unpacking the Any does
// not check the length and Address panics on it, so the handler has to.
func TestCreateValidatorMalformedMlDsa65Key(t *testing.T) {
	valid, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	validKey := valid.PubKey().Bytes()

	for name, key := range map[string][]byte{
		"empty":     nil,
		"truncated": validKey[:len(validKey)-1],
		"oversized": append(append([]byte{}, validKey...), 0),
		"ed25519":   make([]byte, 32),
	} {
		t.Run(name, func(t *testing.T) {
			app, priv := setupWithPubKeyTypes(t, []string{cmttypes.ABCIPubKeyTypeEd25519, cmtmldsa65.KeyType})

			res, updates := deliverCreateValidator(t, app, priv, mldsa65Any(t, key))
			require.Equal(t, sdkerrors.ErrInvalidPubKey.ABCICode(), res.Code, res.Log)
			require.Equal(t, sdkerrors.ErrInvalidPubKey.Codespace(), res.Codespace)
			require.NotContains(t, res.Log, "panic")
			require.Empty(t, updates)

			_, err := app.StakingKeeper.GetValidator(app.NewContext(true), sdk.ValAddress(priv.PubKey().Address()))
			require.ErrorIs(t, err, stakingtypes.ErrNoValidatorFound)
		})
	}
}

// TestCreateValidatorMlDsa65Admission checks that a well-formed ML-DSA key is
// refused until the consensus params allow it, and that once they do the
// validator update is one celestia-core accepts at the SDK's address.
func TestCreateValidatorMlDsa65Admission(t *testing.T) {
	valid, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	pk := valid.PubKey()

	t.Run("not allowed by default", func(t *testing.T) {
		app, priv := setupWithPubKeyTypes(t, simtestutil.DefaultConsensusParams.Validator.PubKeyTypes)

		res, updates := deliverCreateValidator(t, app, priv, mldsa65Any(t, pk.Bytes()))
		require.Equal(t, stakingtypes.ErrValidatorPubKeyTypeNotSupported.ABCICode(), res.Code, res.Log)
		require.Equal(t, stakingtypes.ModuleName, res.Codespace)
		require.Empty(t, updates)
	})

	t.Run("allowed by consensus params", func(t *testing.T) {
		app, priv := setupWithPubKeyTypes(t, []string{cmttypes.ABCIPubKeyTypeEd25519, cmtmldsa65.KeyType})

		res, updates := deliverCreateValidator(t, app, priv, mldsa65Any(t, pk.Bytes()))
		require.Zero(t, res.Code, res.Log)
		require.Len(t, updates, 1)

		cmtUpdates, err := cmttypes.PB2TM.ValidatorUpdates(updates)
		require.NoError(t, err)
		require.Equal(t, int64(5), cmtUpdates[0].VotingPower)
		require.Equal(t, cmtmldsa65.KeyType, cmtUpdates[0].PubKey.Type())
		require.Equal(t, pk.Address().Bytes(), cmtUpdates[0].Address.Bytes())

		val, err := app.StakingKeeper.GetValidatorByConsAddr(app.NewContext(true), sdk.GetConsAddress(pk))
		require.NoError(t, err)
		require.Equal(t, sdk.ValAddress(priv.PubKey().Address()).String(), val.OperatorAddress)
	})
}
