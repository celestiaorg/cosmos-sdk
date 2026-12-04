package simapp

import (
	"encoding/hex"
	"testing"
	"time"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// TestStakingMigrate5to6 runs the registered staking migration over params
// bytes written by the consensus version 5 keeper, which had no rotation fee.
func TestStakingMigrate5to6(t *testing.T) {
	// SetParams(NewParams(504h, 100, 7, 10000, "utia", 0.05)) at commit 1126a2781.
	v5Params, err := hex.DecodeString("0a040880df6e1064180720904e2a047574696132113530303030303030303030303030303030")
	require.NoError(t, err)

	app := Setup(t, false)
	ctx := app.NewUncachedContext(false, cmtproto.Header{Height: 1, Time: time.Now()})
	ctx.KVStore(app.GetKey(stakingtypes.StoreKey)).Set(stakingtypes.ParamsKey, v5Params)

	before, err := app.StakingKeeper.GetParams(ctx)
	require.NoError(t, err)
	require.True(t, before.KeyRotationFee.Amount.IsNil())

	fromVM := app.ModuleManager.GetVersionMap()
	require.Equal(t, uint64(6), fromVM[stakingtypes.ModuleName])
	fromVM[stakingtypes.ModuleName] = 5
	toVM, err := app.ModuleManager.RunMigrations(ctx, app.Configurator(), module.VersionMap(fromVM))
	require.NoError(t, err)
	require.Equal(t, uint64(6), toVM[stakingtypes.ModuleName])

	after, err := app.StakingKeeper.GetParams(ctx)
	require.NoError(t, err)
	require.Equal(t, sdk.NewCoin("utia", stakingtypes.DefaultKeyRotationFeeAmount), after.KeyRotationFee)
	after.KeyRotationFee = before.KeyRotationFee
	require.Equal(t, before, after)
	require.Equal(t, "utia", after.BondDenom)
	require.Equal(t, 504*time.Hour, after.UnbondingTime)
	require.Equal(t, sdkmath.LegacyNewDecWithPrec(5, 2), after.MinCommissionRate)
}
