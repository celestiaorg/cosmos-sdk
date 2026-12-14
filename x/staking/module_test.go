package staking_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	modulev1 "cosmossdk.io/api/cosmos/staking/module/v1"
	"cosmossdk.io/depinject"
	"cosmossdk.io/log"

	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authKeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/staking"
	"github.com/cosmos/cosmos-sdk/x/staking/keeper"
	"github.com/cosmos/cosmos-sdk/x/staking/testutil"
	"github.com/cosmos/cosmos-sdk/x/staking/types"
)

func TestItCreatesModuleAccountOnInitBlock(t *testing.T) {
	var accountKeeper authKeeper.AccountKeeper
	app, err := simtestutil.SetupAtGenesis(
		depinject.Configs(
			testutil.AppConfig,
			depinject.Supply(log.NewNopLogger()),
		), &accountKeeper)
	require.NoError(t, err)

	ctx := app.BaseApp.NewContext(false)
	acc := accountKeeper.GetAccount(ctx, authtypes.NewModuleAddress(types.BondedPoolName))
	require.NotNil(t, acc)

	acc = accountKeeper.GetAccount(ctx, authtypes.NewModuleAddress(types.NotBondedPoolName))
	require.NotNil(t, acc)

	acc = accountKeeper.GetAccount(ctx, authtypes.NewModuleAddress(types.KeyRotationFeePoolName))
	require.NotNil(t, acc)
}

// rotationHooks is a StakingHooks stub that also implements ConsKeyRotationHooks.
type rotationHooks struct {
	types.StakingHooks
	err error
}

func (h rotationHooks) BeforeValidatorConsKeyRotated(context.Context, sdk.ValAddress, sdk.ConsAddress) error {
	return h.err
}

func TestInvokeSetStakingHooksKeepsConsKeyRotationHooks(t *testing.T) {
	errRejected := errors.New("rejected")
	k := &keeper.Keeper{}
	err := staking.InvokeSetStakingHooks(&modulev1.Module{}, k, map[string]types.StakingHooksWrapper{
		"a": {StakingHooks: rotationHooks{}},
		"b": {StakingHooks: rotationHooks{err: errRejected}},
	})
	require.NoError(t, err)

	hooks, ok := k.Hooks().(types.ConsKeyRotationHooks)
	require.True(t, ok)
	require.ErrorIs(t, hooks.BeforeValidatorConsKeyRotated(context.Background(), nil, nil), errRejected)
}
