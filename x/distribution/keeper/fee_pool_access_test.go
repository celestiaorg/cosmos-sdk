package keeper_test

import (
	"fmt"
	"testing"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/distribution"
	"github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	distrtestutil "github.com/cosmos/cosmos-sdk/x/distribution/testutil"
	disttypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// feePoolFixture holds a distribution keeper with one validator and one delegator.
type feePoolFixture struct {
	ctx     sdk.Context
	keeper  keeper.Keeper
	staking *distrtestutil.MockStakingKeeper
	bank    *distrtestutil.MockBankKeeper
	val     stakingtypes.Validator
	valAddr sdk.ValAddress
	delAddr sdk.AccAddress
}

// newFeePoolFixture creates a validator with 0% commission and a self delegation.
func newFeePoolFixture(t *testing.T) *feePoolFixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	key := storetypes.NewKVStoreKey(disttypes.StoreKey)
	storeService := runtime.NewKVStoreService(key)
	testCtx := testutil.DefaultContextWithDB(t, key, storetypes.NewTransientStoreKey("transient_test"))
	encCfg := moduletestutil.MakeTestEncodingConfig(distribution.AppModuleBasic{})
	ctx := testCtx.Ctx.WithBlockHeader(cmtproto.Header{Height: 1})

	bankKeeper := distrtestutil.NewMockBankKeeper(ctrl)
	stakingKeeper := distrtestutil.NewMockStakingKeeper(ctrl)
	accountKeeper := distrtestutil.NewMockAccountKeeper(ctrl)

	accountKeeper.EXPECT().GetModuleAddress("distribution").Return(distrAcc.GetAddress())
	accountKeeper.EXPECT().AddressCodec().Return(address.NewBech32Codec(sdk.Bech32MainPrefix)).AnyTimes()
	accountKeeper.EXPECT().GetAccount(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	stakingKeeper.EXPECT().ValidatorAddressCodec().Return(address.NewBech32Codec(sdk.Bech32PrefixValAddr)).AnyTimes()
	stakingKeeper.EXPECT().BondDenom(gomock.Any()).Return(sdk.DefaultBondDenom, nil).AnyTimes()

	distrKeeper := keeper.NewKeeper(
		encCfg.Codec,
		storeService,
		accountKeeper,
		bankKeeper,
		stakingKeeper,
		"fee_collector",
		authtypes.NewModuleAddress("gov").String(),
	)
	require.NoError(t, distrKeeper.FeePool.Set(ctx, disttypes.InitialFeePool()))
	require.NoError(t, distrKeeper.Params.Set(ctx, disttypes.DefaultParams()))

	valAddr := sdk.ValAddress(valConsAddr0)
	delAddr := sdk.AccAddress(valAddr)
	val, err := distrtestutil.CreateValidator(valConsPk0, math.NewInt(100))
	require.NoError(t, err)
	val.Commission = stakingtypes.NewCommission(math.LegacyZeroDec(), math.LegacyZeroDec(), math.LegacyZeroDec())

	del := stakingtypes.NewDelegation(delAddr.String(), valAddr.String(), val.DelegatorShares)
	stakingKeeper.EXPECT().Validator(gomock.Any(), valAddr).Return(val, nil).AnyTimes()
	stakingKeeper.EXPECT().Delegation(gomock.Any(), delAddr, valAddr).Return(del, nil).AnyTimes()

	require.NoError(t, distrtestutil.CallCreateValidatorHooks(ctx, distrKeeper, delAddr, valAddr))

	return &feePoolFixture{
		ctx:     ctx.WithBlockHeight(ctx.BlockHeight() + 1),
		keeper:  distrKeeper,
		staking: stakingKeeper,
		bank:    bankKeeper,
		val:     val,
		valAddr: valAddr,
		delAddr: delAddr,
	}
}

// manyDenomFeePool returns a fee pool that holds n denoms.
func manyDenomFeePool(n int) disttypes.FeePool {
	coins := make(sdk.DecCoins, 0, n)
	for i := range n {
		coins = append(coins, sdk.NewInt64DecCoin(fmt.Sprintf("denom%04d", i), 1_000_000))
	}
	return disttypes.FeePool{CommunityPool: coins.Sort()}
}

// gasWithFeePool sets the fee pool on a branch of ctx and returns the gas that fn uses.
func gasWithFeePool(t *testing.T, ctx sdk.Context, k keeper.Keeper, pool disttypes.FeePool, fn func(ctx sdk.Context) error) (uint64, disttypes.FeePool) {
	t.Helper()
	cacheCtx, _ := ctx.CacheContext()
	require.NoError(t, k.FeePool.Set(cacheCtx, pool))
	cacheCtx = cacheCtx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	require.NoError(t, fn(cacheCtx))
	gas := cacheCtx.GasMeter().GasConsumed()
	got, err := k.FeePool.Get(cacheCtx)
	require.NoError(t, err)
	return gas, got
}

// requireGasIndependentOfFeePool asserts that fn uses the same gas with an empty
// and with a large fee pool, and that fn does not change the fee pool.
func requireGasIndependentOfFeePool(t *testing.T, ctx sdk.Context, k keeper.Keeper, fn func(ctx sdk.Context) error) {
	t.Helper()
	large := manyDenomFeePool(500)
	gasEmpty, poolEmpty := gasWithFeePool(t, ctx, k, disttypes.InitialFeePool(), fn)
	gasLarge, poolLarge := gasWithFeePool(t, ctx, k, large, fn)
	require.Equal(t, gasEmpty, gasLarge, "gas must not depend on the fee pool size")
	require.True(t, poolEmpty.CommunityPool.IsZero())
	require.Equal(t, large.CommunityPool, poolLarge.CommunityPool)
}

func TestWithdrawDelegationRewards_ZeroRemainderSkipsFeePool(t *testing.T) {
	testCases := []struct {
		name     string
		withdraw func(f *feePoolFixture) func(ctx sdk.Context) error
	}{
		{
			name: "withdraw rewards",
			withdraw: func(f *feePoolFixture) func(ctx sdk.Context) error {
				return func(ctx sdk.Context) error {
					_, err := f.keeper.WithdrawDelegationRewards(ctx, f.delAddr, f.valAddr)
					return err
				}
			},
		},
		{
			name: "delegation shares modified hook",
			withdraw: func(f *feePoolFixture) func(ctx sdk.Context) error {
				return func(ctx sdk.Context) error {
					return f.keeper.Hooks().BeforeDelegationSharesModified(ctx, f.delAddr, f.valAddr)
				}
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFeePoolFixture(t)
			f.bank.EXPECT().SendCoinsFromModuleToAccount(gomock.Any(), disttypes.ModuleName, gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

			// whole token rewards leave no remainder
			tokens := sdk.DecCoins{sdk.NewInt64DecCoin(sdk.DefaultBondDenom, 10)}
			require.NoError(t, f.keeper.AllocateTokensToValidator(f.ctx, f.val, tokens))

			requireGasIndependentOfFeePool(t, f.ctx, f.keeper, tc.withdraw(f))
		})
	}
}

func TestWithdrawDelegationRewards_RemainderToFeePool(t *testing.T) {
	f := newFeePoolFixture(t)
	expRewards := sdk.NewCoins(sdk.NewInt64Coin(sdk.DefaultBondDenom, 10))
	f.bank.EXPECT().SendCoinsFromModuleToAccount(gomock.Any(), disttypes.ModuleName, f.delAddr, expRewards).Return(nil)

	initPool := sdk.DecCoins{sdk.NewInt64DecCoin(sdk.DefaultBondDenom, 7)}
	require.NoError(t, f.keeper.FeePool.Set(f.ctx, disttypes.FeePool{CommunityPool: initPool}))

	// 10.5 tokens of rewards leave a remainder of 0.5
	tokens := sdk.DecCoins{sdk.NewDecCoinFromDec(sdk.DefaultBondDenom, math.LegacyNewDecWithPrec(105, 1))}
	require.NoError(t, f.keeper.AllocateTokensToValidator(f.ctx, f.val, tokens))

	rewards, err := f.keeper.WithdrawDelegationRewards(f.ctx, f.delAddr, f.valAddr)
	require.NoError(t, err)
	require.Equal(t, expRewards, rewards)

	feePool, err := f.keeper.FeePool.Get(f.ctx)
	require.NoError(t, err)
	remainder := sdk.DecCoins{sdk.NewDecCoinFromDec(sdk.DefaultBondDenom, math.LegacyNewDecWithPrec(5, 1))}
	require.Equal(t, initPool.Add(remainder...), feePool.CommunityPool)
}

func TestIncrementValidatorPeriod_ZeroRewardsSkipsFeePool(t *testing.T) {
	f := newFeePoolFixture(t)

	// a validator without tokens moves its current rewards to the fee pool
	val := f.val
	val.Tokens = math.ZeroInt()

	requireGasIndependentOfFeePool(t, f.ctx, f.keeper, func(ctx sdk.Context) error {
		_, err := f.keeper.IncrementValidatorPeriod(ctx, val)
		return err
	})
}

func TestAfterValidatorRemoved_ZeroAmountsSkipFeePool(t *testing.T) {
	f := newFeePoolFixture(t)

	requireGasIndependentOfFeePool(t, f.ctx, f.keeper, func(ctx sdk.Context) error {
		return f.keeper.Hooks().AfterValidatorRemoved(ctx, valConsAddr0, f.valAddr)
	})
}

func TestAfterValidatorRemoved_RemainderToFeePool(t *testing.T) {
	f := newFeePoolFixture(t)
	f.bank.EXPECT().SendCoinsFromModuleToAccount(gomock.Any(), disttypes.ModuleName, f.delAddr, sdk.NewCoins(sdk.NewInt64Coin(sdk.DefaultBondDenom, 2))).Return(nil)

	// 2.5 tokens of commission and 0.25 tokens of other outstanding rewards
	commission := sdk.DecCoins{sdk.NewDecCoinFromDec(sdk.DefaultBondDenom, math.LegacyNewDecWithPrec(25, 1))}
	dust := sdk.DecCoins{sdk.NewDecCoinFromDec(sdk.DefaultBondDenom, math.LegacyNewDecWithPrec(25, 2))}
	require.NoError(t, f.keeper.SetValidatorAccumulatedCommission(f.ctx, f.valAddr, disttypes.ValidatorAccumulatedCommission{Commission: commission}))
	require.NoError(t, f.keeper.SetValidatorOutstandingRewards(f.ctx, f.valAddr, disttypes.ValidatorOutstandingRewards{Rewards: commission.Add(dust...)}))

	require.NoError(t, f.keeper.Hooks().AfterValidatorRemoved(f.ctx, valConsAddr0, f.valAddr))

	feePool, err := f.keeper.FeePool.Get(f.ctx)
	require.NoError(t, err)
	exp := sdk.DecCoins{sdk.NewDecCoinFromDec(sdk.DefaultBondDenom, math.LegacyNewDecWithPrec(75, 2))}
	require.Equal(t, exp, feePool.CommunityPool)
}

func TestMsgFundCommunityPool_BondDenomOnly(t *testing.T) {
	bond := sdk.NewInt64Coin(sdk.DefaultBondDenom, 100)
	other := sdk.NewInt64Coin("other", 100)

	testCases := []struct {
		name   string
		amount sdk.Coins
		expErr string
	}{
		{name: "bond denom", amount: sdk.NewCoins(bond)},
		{name: "other denom", amount: sdk.NewCoins(other), expErr: "only the bond denom stake is accepted"},
		{name: "bond denom and other denom", amount: sdk.NewCoins(bond, other), expErr: "only the bond denom stake is accepted"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFeePoolFixture(t)
			msgServer := keeper.NewMsgServerImpl(f.keeper)
			initPool, err := f.keeper.FeePool.Get(f.ctx)
			require.NoError(t, err)

			if tc.expErr == "" {
				f.bank.EXPECT().SendCoinsFromAccountToModule(gomock.Any(), f.delAddr, disttypes.ModuleName, tc.amount).Return(nil)
			}
			// a rejected message makes no bank keeper call
			_, err = msgServer.FundCommunityPool(f.ctx, disttypes.NewMsgFundCommunityPool(tc.amount, f.delAddr.String()))

			feePool, getErr := f.keeper.FeePool.Get(f.ctx)
			require.NoError(t, getErr)
			if tc.expErr != "" {
				require.ErrorContains(t, err, tc.expErr)
				require.Equal(t, initPool, feePool)
				return
			}
			require.NoError(t, err)
			require.Equal(t, sdk.NewDecCoinsFromCoins(tc.amount...), feePool.CommunityPool)
		})
	}
}
