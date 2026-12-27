package keeper_test

import (
	"time"

	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	sdk "github.com/cosmos/cosmos-sdk/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

func (s *KeeperTestSuite) TestAfterValidatorBonded() {
	ctx, keeper := s.ctx, s.slashingKeeper
	require := s.Require()

	valAddr := sdk.ValAddress(consAddr.Bytes())
	keeper.Hooks().AfterValidatorBonded(ctx, consAddr, valAddr)

	_, err := keeper.GetValidatorSigningInfo(ctx, consAddr)
	require.NoError(err)
}

func (s *KeeperTestSuite) TestAfterValidatorCreatedOrRemoved() {
	ctx, keeper := s.ctx, s.slashingKeeper
	require := s.Require()

	_, pubKey, addr := testdata.KeyTestPubAddr()
	valAddr := sdk.ValAddress(addr)

	validator, err := stakingtypes.NewValidator(sdk.ValAddress(addr).String(), pubKey, stakingtypes.Description{})
	require.NoError(err)

	s.stakingKeeper.EXPECT().Validator(ctx, valAddr).Return(validator, nil)
	err = keeper.Hooks().AfterValidatorCreated(ctx, valAddr)
	require.NoError(err)

	ePubKey, err := keeper.GetPubkey(ctx, addr.Bytes())
	require.NoError(err)
	require.Equal(ePubKey, pubKey)

	err = keeper.Hooks().AfterValidatorRemoved(ctx, sdk.ConsAddress(addr), nil)
	require.NoError(err)

	_, err = keeper.GetPubkey(ctx, addr.Bytes())
	require.Error(err)
}

func (s *KeeperTestSuite) TestAfterValidatorCreatedTombstoned() {
	ctx, keeper := s.ctx, s.slashingKeeper
	require := s.Require()

	for _, tombstoned := range []bool{true, false} {
		_, pubKey, addr := testdata.KeyTestPubAddr()
		valAddr := sdk.ValAddress(addr)
		newConsAddr := sdk.ConsAddress(addr)
		validator, err := stakingtypes.NewValidator(valAddr.String(), pubKey, stakingtypes.Description{})
		require.NoError(err)

		// signing info that a removed validator left behind
		info := slashingtypes.NewValidatorSigningInfo(newConsAddr, 10, 3, time.Unix(100, 0), tombstoned, 1)
		require.NoError(keeper.SetValidatorSigningInfo(ctx, newConsAddr, info))

		s.stakingKeeper.EXPECT().Validator(ctx, valAddr).Return(validator, nil)
		err = keeper.Hooks().AfterValidatorCreated(ctx, valAddr)
		_, pubkeyErr := keeper.GetPubkey(ctx, addr.Bytes())
		if tombstoned {
			require.ErrorIs(err, slashingtypes.ErrValidatorTombstoned)
			require.Error(pubkeyErr)
		} else {
			require.NoError(err)
			require.NoError(pubkeyErr)
		}
	}
}

// TestAfterValidatorCreatedTombstoneCheckGas asserts that the tombstone check
// consumes no gas for a consensus key that is not tombstoned, so the gas of
// MsgCreateValidator stays the same for these keys.
func (s *KeeperTestSuite) TestAfterValidatorCreatedTombstoneCheckGas() {
	keeper := s.slashingKeeper
	require := s.Require()

	for _, hasSigningInfo := range []bool{false, true} {
		_, pubKey, addr := testdata.KeyTestPubAddr()
		valAddr := sdk.ValAddress(addr)
		newConsAddr := sdk.ConsAddress(addr)
		validator, err := stakingtypes.NewValidator(valAddr.String(), pubKey, stakingtypes.Description{})
		require.NoError(err)

		if hasSigningInfo {
			info := slashingtypes.NewValidatorSigningInfo(newConsAddr, 10, 3, time.Unix(100, 0), false, 1)
			require.NoError(keeper.SetValidatorSigningInfo(s.ctx, newConsAddr, info))
		}

		// the gas that the hook consumed before the tombstone check existed
		wantCtx := s.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
		require.NoError(keeper.AddPubkey(wantCtx, pubKey))
		want := wantCtx.GasMeter().GasConsumed()
		require.NotZero(want)

		gotCtx := s.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
		s.stakingKeeper.EXPECT().Validator(gotCtx, valAddr).Return(validator, nil)
		require.NoError(keeper.Hooks().AfterValidatorCreated(gotCtx, valAddr))
		require.Equal(want, gotCtx.GasMeter().GasConsumed(), "hasSigningInfo=%t", hasSigningInfo)
	}
}
