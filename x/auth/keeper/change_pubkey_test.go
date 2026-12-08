package keeper_test

import (
	storetypes "cosmossdk.io/store/types"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256r1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

// changePubKeyMsg returns a MsgChangePubKey for acc whose proof of possession
// is signed by newPriv over the given chain ID.
func (suite *KeeperTestSuite) changePubKeyMsg(acc sdk.AccountI, newPriv cryptotypes.PrivKey, chainID string) *types.MsgChangePubKey {
	signBytes := types.ChangePubKeySignBytes(chainID, acc.GetAccountNumber(), acc.GetAddress(), newPriv.PubKey())
	sig, err := newPriv.Sign(signBytes)
	suite.Require().NoError(err)
	msg, err := types.NewMsgChangePubKey(acc.GetAddress().String(), newPriv.PubKey(), sig)
	suite.Require().NoError(err)
	return msg
}

func (suite *KeeperTestSuite) newAccountWithPubKey() (sdk.AccountI, cryptotypes.PrivKey) {
	priv := secp256k1.GenPrivKey()
	acc := suite.accountKeeper.NewAccountWithAddress(suite.ctx, sdk.AccAddress(priv.PubKey().Address()))
	suite.Require().NoError(acc.SetPubKey(priv.PubKey()))
	suite.accountKeeper.SetAccount(suite.ctx, acc)
	return acc, priv
}

func (suite *KeeperTestSuite) TestChangePubKey() {
	suite.ctx = suite.ctx.WithChainID("test-chain")
	params := types.DefaultParams()
	suite.Require().NoError(suite.accountKeeper.Params.Set(suite.ctx, params))

	for _, newPriv := range []cryptotypes.PrivKey{secp256k1.GenPrivKey(), ed25519.GenPrivKey()} {
		acc, _ := suite.newAccountWithPubKey()
		msg := suite.changePubKeyMsg(acc, newPriv, "test-chain")

		ctx := suite.ctx.WithGasMeter(storeGasMeter()).WithEventManager(sdk.NewEventManager())
		_, err := suite.msgServer.ChangePubKey(ctx, msg)
		suite.Require().NoError(err)

		got := suite.accountKeeper.GetAccount(suite.ctx, acc.GetAddress())
		suite.Require().True(newPriv.PubKey().Equals(got.GetPubKey()))
		suite.Require().Equal(acc.GetAccountNumber(), got.GetAccountNumber())
		suite.Require().Equal(acc.GetSequence(), got.GetSequence())

		events := ctx.EventManager().Events()
		suite.Require().Len(events, 1)
		suite.Require().Equal(types.EventTypeChangePubKey, events[0].Type)

		verifyCost := params.SigVerifyCostSecp256k1
		if _, ok := newPriv.(*ed25519.PrivKey); ok {
			verifyCost = params.SigVerifyCostED25519
		}
		suite.Require().GreaterOrEqual(ctx.GasMeter().GasConsumed(), verifyCost)
	}
}

func (suite *KeeperTestSuite) TestChangePubKeyAfterCodecRoundTrip() {
	suite.ctx = suite.ctx.WithChainID("test-chain")
	suite.Require().NoError(suite.accountKeeper.Params.Set(suite.ctx, types.DefaultParams()))
	acc, _ := suite.newAccountWithPubKey()
	newPriv := ed25519.GenPrivKey()

	bz, err := suite.encCfg.Codec.MarshalJSON(suite.changePubKeyMsg(acc, newPriv, "test-chain"))
	suite.Require().NoError(err)
	var decoded types.MsgChangePubKey
	suite.Require().NoError(suite.encCfg.Codec.UnmarshalJSON(bz, &decoded))

	_, err = suite.msgServer.ChangePubKey(suite.ctx, &decoded)
	suite.Require().NoError(err)
	suite.Require().True(newPriv.PubKey().Equals(suite.accountKeeper.GetAccount(suite.ctx, acc.GetAddress()).GetPubKey()))
}

func (suite *KeeperTestSuite) TestChangePubKeyRejects() {
	suite.ctx = suite.ctx.WithChainID("test-chain")
	suite.Require().NoError(suite.accountKeeper.Params.Set(suite.ctx, types.DefaultParams()))

	r1Priv, err := secp256r1.GenPrivKey()
	suite.Require().NoError(err)

	testCases := []struct {
		name   string
		msg    func() *types.MsgChangePubKey
		expErr error
	}{
		{
			name: "invalid address",
			msg: func() *types.MsgChangePubKey {
				msg := suite.changePubKeyMsg(mustAccount(suite.newAccountWithPubKey()), secp256k1.GenPrivKey(), "test-chain")
				msg.Address = "invalid"
				return msg
			},
			expErr: sdkerrors.ErrInvalidAddress,
		},
		{
			name: "missing public key",
			msg: func() *types.MsgChangePubKey {
				msg := suite.changePubKeyMsg(mustAccount(suite.newAccountWithPubKey()), secp256k1.GenPrivKey(), "test-chain")
				msg.PubKey = nil
				return msg
			},
			expErr: sdkerrors.ErrInvalidPubKey,
		},
		{
			name: "public key that is not a key",
			msg: func() *types.MsgChangePubKey {
				msg := suite.changePubKeyMsg(mustAccount(suite.newAccountWithPubKey()), secp256k1.GenPrivKey(), "test-chain")
				notAKey, err := codectypes.NewAnyWithValue(&types.Params{})
				suite.Require().NoError(err)
				msg.PubKey = notAKey
				return msg
			},
			expErr: sdkerrors.ErrInvalidPubKey,
		},
		{
			name: "unsupported key type",
			msg: func() *types.MsgChangePubKey {
				return suite.changePubKeyMsg(mustAccount(suite.newAccountWithPubKey()), r1Priv, "test-chain")
			},
			expErr: sdkerrors.ErrInvalidPubKey,
		},
		{
			name: "secp256k1 key of the wrong length",
			msg: func() *types.MsgChangePubKey {
				acc, _ := suite.newAccountWithPubKey()
				msg, err := types.NewMsgChangePubKey(acc.GetAddress().String(), &secp256k1.PubKey{Key: []byte{2, 3}}, make([]byte, 64))
				suite.Require().NoError(err)
				return msg
			},
			expErr: sdkerrors.ErrInvalidPubKey,
		},
		{
			name: "ed25519 key of the wrong length",
			msg: func() *types.MsgChangePubKey {
				acc, _ := suite.newAccountWithPubKey()
				msg, err := types.NewMsgChangePubKey(acc.GetAddress().String(), &ed25519.PubKey{Key: make([]byte, 33)}, make([]byte, 64))
				suite.Require().NoError(err)
				return msg
			},
			expErr: sdkerrors.ErrInvalidPubKey,
		},
		{
			name: "unknown account",
			msg: func() *types.MsgChangePubKey {
				acc := suite.accountKeeper.NewAccountWithAddress(suite.ctx, sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address()))
				return suite.changePubKeyMsg(acc, secp256k1.GenPrivKey(), "test-chain")
			},
			expErr: sdkerrors.ErrUnknownAddress,
		},
		{
			name: "module account",
			msg: func() *types.MsgChangePubKey {
				return suite.changePubKeyMsg(suite.accountKeeper.GetModuleAccount(suite.ctx, types.FeeCollectorName), secp256k1.GenPrivKey(), "test-chain")
			},
			expErr: sdkerrors.ErrUnauthorized,
		},
		{
			name: "new key equals the current one",
			msg: func() *types.MsgChangePubKey {
				acc, priv := suite.newAccountWithPubKey()
				return suite.changePubKeyMsg(acc, priv, "test-chain")
			},
			expErr: sdkerrors.ErrInvalidPubKey,
		},
		{
			name: "proof of possession for another chain",
			msg: func() *types.MsgChangePubKey {
				return suite.changePubKeyMsg(mustAccount(suite.newAccountWithPubKey()), secp256k1.GenPrivKey(), "other-chain")
			},
			expErr: sdkerrors.ErrUnauthorized,
		},
		{
			name: "proof of possession for another account",
			msg: func() *types.MsgChangePubKey {
				other, _ := suite.newAccountWithPubKey()
				msg := suite.changePubKeyMsg(other, secp256k1.GenPrivKey(), "test-chain")
				msg.Address = mustAccount(suite.newAccountWithPubKey()).GetAddress().String()
				return msg
			},
			expErr: sdkerrors.ErrUnauthorized,
		},
		{
			name: "proof of possession by another key",
			msg: func() *types.MsgChangePubKey {
				acc, _ := suite.newAccountWithPubKey()
				msg := suite.changePubKeyMsg(acc, secp256k1.GenPrivKey(), "test-chain")
				pk, err := codectypes.NewAnyWithValue(secp256k1.GenPrivKey().PubKey())
				suite.Require().NoError(err)
				msg.PubKey = pk
				return msg
			},
			expErr: sdkerrors.ErrUnauthorized,
		},
		{
			name: "missing proof of possession",
			msg: func() *types.MsgChangePubKey {
				msg := suite.changePubKeyMsg(mustAccount(suite.newAccountWithPubKey()), ed25519.GenPrivKey(), "test-chain")
				msg.PubKeySignature = nil
				return msg
			},
			expErr: sdkerrors.ErrUnauthorized,
		},
	}

	for _, tc := range testCases {
		suite.Run(tc.name, func() {
			msg := tc.msg()
			addr, addrErr := sdk.AccAddressFromBech32(msg.Address)
			var before sdk.AccountI
			if addrErr == nil {
				before = suite.accountKeeper.GetAccount(suite.ctx, addr)
			}

			_, err := suite.msgServer.ChangePubKey(suite.ctx, msg)
			suite.Require().ErrorIs(err, tc.expErr)

			if before != nil {
				suite.Require().Equal(before, suite.accountKeeper.GetAccount(suite.ctx, addr), "account must not change")
			}
		})
	}
}

func mustAccount(acc sdk.AccountI, _ cryptotypes.PrivKey) sdk.AccountI { return acc }

func storeGasMeter() storetypes.GasMeter { return storetypes.NewInfiniteGasMeter() }
