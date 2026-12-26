package keeper_test

import (
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"gotest.tools/v3/assert"

	evidencetypes "cosmossdk.io/x/evidence/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtestutil "github.com/cosmos/cosmos-sdk/x/staking/testutil"
)

// setSigningInfo stores signing info for consAddr with the given tombstone flag.
func setSigningInfo(t *testing.T, f *fixture, consAddr sdk.ConsAddress, tombstoned bool) {
	t.Helper()
	info := slashingtypes.NewValidatorSigningInfo(consAddr, 1, 0, time.Unix(0, 0), tombstoned, 0)
	assert.NilError(t, f.slashingKeeper.SetValidatorSigningInfo(f.sdkCtx, consAddr, info))
}

func TestCreateValidator_TombstonedConsKey(t *testing.T) {
	t.Parallel()
	f := initFixture(t)
	ctx := f.sdkCtx.WithIsCheckTx(false).WithBlockHeight(1)
	populateValidators(t, f)
	tstaking := stakingtestutil.NewHelper(t, ctx, f.stakingKeeper)

	// signing info left behind by a removed validator that was tombstoned
	setSigningInfo(t, f, sdk.ConsAddress(pubkeys[0].Address()), true)
	msg := tstaking.CreateValidatorMsg(valAddresses[0], pubkeys[0], sdk.TokensFromConsensusPower(100, sdk.DefaultPowerReduction))
	msg.Description.Moniker = "validator"
	_, err := tstaking.CreateValidatorWithMsg(ctx, msg)
	assert.ErrorIs(t, err, slashingtypes.ErrValidatorTombstoned)

	// signing info left behind by a removed validator that was not tombstoned
	setSigningInfo(t, f, sdk.ConsAddress(pubkeys[1].Address()), false)
	tstaking.CreateValidatorWithValPower(valAddresses[1], pubkeys[1], 100, true)

	// a key without signing info
	tstaking.CreateValidatorWithValPower(valAddresses[2], pubkeys[2], 100, true)
}

func TestHandleDoubleSign_NotJailedWithTombstonedSigningInfo(t *testing.T) {
	t.Parallel()
	f := initFixture(t)
	ctx := f.sdkCtx.WithIsCheckTx(false).WithBlockHeight(1)
	populateValidators(t, f)

	power := int64(100)
	operatorAddr, valpubkey := valAddresses[0], pubkeys[0]
	consAddr := sdk.ConsAddress(valpubkey.Address())
	tstaking := stakingtestutil.NewHelper(t, ctx, f.stakingKeeper)
	tstaking.CreateValidatorWithValPower(operatorAddr, valpubkey, power, true)
	_, err := f.stakingKeeper.EndBlocker(ctx)
	assert.NilError(t, err)

	// a bonded validator whose signing info is already tombstoned
	setSigningInfo(t, f, consAddr, true)
	val, err := f.stakingKeeper.Validator(ctx, operatorAddr)
	assert.NilError(t, err)
	assert.Assert(t, val.IsBonded())
	assert.Assert(t, !val.IsJailed())
	oldTokens := val.GetTokens()

	ctx = ctx.WithCometInfo(NewCometInfo(abci.RequestFinalizeBlock{
		Misbehavior: []abci.Misbehavior{{
			Validator: abci.Validator{Address: valpubkey.Address(), Power: power},
			Type:      abci.MisbehaviorType_DUPLICATE_VOTE,
			Time:      time.Now().UTC(),
			Height:    1,
		}},
	}))
	assert.NilError(t, f.evidenceKeeper.BeginBlocker(ctx))

	val, err = f.stakingKeeper.Validator(ctx, operatorAddr)
	assert.NilError(t, err)
	assert.Assert(t, val.IsJailed())
	slashedTokens := val.GetTokens()
	assert.Assert(t, slashedTokens.LT(oldTokens))
	info, err := f.slashingKeeper.GetValidatorSigningInfo(ctx, consAddr)
	assert.NilError(t, err)
	assert.Assert(t, info.Tombstoned)
	assert.Assert(t, info.JailedUntil.Equal(evidencetypes.DoubleSignJailEndTime))

	// the same evidence again is ignored: the validator is jailed and tombstoned
	assert.NilError(t, f.evidenceKeeper.BeginBlocker(ctx))
	val, err = f.stakingKeeper.Validator(ctx, operatorAddr)
	assert.NilError(t, err)
	assert.Assert(t, val.GetTokens().Equal(slashedTokens))

	iter, err := f.evidenceKeeper.Evidences.Iterate(ctx, nil)
	assert.NilError(t, err)
	values, err := iter.Values()
	assert.NilError(t, err)
	assert.Equal(t, 1, len(values))
}
