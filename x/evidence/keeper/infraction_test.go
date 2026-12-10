package keeper_test

import (
	"errors"
	"time"

	"github.com/golang/mock/gomock"

	"cosmossdk.io/math"
	"cosmossdk.io/x/evidence/types"

	"github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// TestHandleEquivocationEvidenceDeletedValidator verifies that evidence naming
// a validator whose record no longer exists in staking state is ignored
// instead of returning an error.
func (suite *KeeperTestSuite) TestHandleEquivocationEvidenceDeletedValidator() {
	pk := ed25519.GenPrivKey()
	evidence := &types.Equivocation{
		Height:           1,
		Power:            100,
		Time:             time.Now().UTC(),
		ConsensusAddress: sdk.ConsAddress(pk.PubKey().Address().Bytes()).String(),
	}

	suite.stakingKeeper.EXPECT().ConsensusAddressCodec().Return(address.NewBech32Codec(sdk.Bech32PrefixConsAddr)).AnyTimes()
	// The staking keeper returns a zero-value validator alongside
	// ErrNoValidatorFound once the validator's record has been deleted.
	suite.stakingKeeper.EXPECT().ValidatorByConsAddr(gomock.Any(), gomock.Any()).Return(stakingtypes.Validator{}, stakingtypes.ErrNoValidatorFound)
	suite.stakingKeeper.EXPECT().ValidatorByHistoricalConsAddr(gomock.Any(), gomock.Any()).Return(stakingtypes.Validator{}, stakingtypes.ErrNoValidatorFound)

	err := suite.evidenceKeeper.HandleEquivocationEvidence(suite.ctx, evidence)
	suite.Require().NoError(err)
}

// TestHandleEquivocationEvidenceHistoricalLookupError verifies that a store
// error from the historical lookup propagates instead of reading as "no such
// validator".
func (suite *KeeperTestSuite) TestHandleEquivocationEvidenceHistoricalLookupError() {
	pk := ed25519.GenPrivKey()
	evidence := &types.Equivocation{
		Height:           1,
		Power:            100,
		Time:             time.Now().UTC(),
		ConsensusAddress: sdk.ConsAddress(pk.PubKey().Address().Bytes()).String(),
	}

	suite.stakingKeeper.EXPECT().ConsensusAddressCodec().Return(address.NewBech32Codec(sdk.Bech32PrefixConsAddr)).AnyTimes()
	suite.stakingKeeper.EXPECT().ValidatorByConsAddr(gomock.Any(), gomock.Any()).Return(stakingtypes.Validator{}, stakingtypes.ErrNoValidatorFound)
	suite.stakingKeeper.EXPECT().ValidatorByHistoricalConsAddr(gomock.Any(), gomock.Any()).Return(stakingtypes.Validator{}, errors.New("boom"))

	err := suite.evidenceKeeper.HandleEquivocationEvidence(suite.ctx, evidence)
	suite.Require().ErrorContains(err, "boom")
}

// TestHandleEquivocationEvidenceRotatedKey verifies that evidence naming a
// key the validator rotated away from punishes the validator under its
// current consensus address, with the infraction's own height and power.
func (suite *KeeperTestSuite) TestHandleEquivocationEvidenceRotatedKey() {
	oldPk, newPk := ed25519.GenPrivKey().PubKey(), ed25519.GenPrivKey().PubKey()
	oldConsAddr, newConsAddr := sdk.ConsAddress(oldPk.Address()), sdk.ConsAddress(newPk.Address())

	validator, err := stakingtypes.NewValidator(sdk.ValAddress(oldPk.Address()).String(), newPk, stakingtypes.Description{})
	suite.Require().NoError(err)
	validator.Status = stakingtypes.Bonded

	ctx := suite.ctx.WithBlockHeight(10)
	evidence := &types.Equivocation{
		Height:           5,
		Power:            100,
		Time:             ctx.BlockTime(),
		ConsensusAddress: oldConsAddr.String(),
	}
	fraction := math.LegacyNewDecWithPrec(5, 2)

	suite.stakingKeeper.EXPECT().ConsensusAddressCodec().Return(address.NewBech32Codec(sdk.Bech32PrefixConsAddr)).AnyTimes()
	suite.stakingKeeper.EXPECT().ValidatorByConsAddr(gomock.Any(), oldConsAddr).Return(stakingtypes.Validator{}, stakingtypes.ErrNoValidatorFound)
	suite.stakingKeeper.EXPECT().ValidatorByHistoricalConsAddr(gomock.Any(), oldConsAddr).Return(validator, nil)

	// Every slashing call is keyed by the current address; an expectation on
	// the old one would not match and fail the test.
	suite.slashingKeeper.EXPECT().GetPubkey(gomock.Any(), cryptotypes.Address(newConsAddr)).Return(newPk, nil)
	suite.slashingKeeper.EXPECT().HasValidatorSigningInfo(gomock.Any(), newConsAddr).Return(true)
	suite.slashingKeeper.EXPECT().IsTombstoned(gomock.Any(), newConsAddr).Return(false)
	suite.slashingKeeper.EXPECT().SlashFractionDoubleSign(gomock.Any()).Return(fraction, nil)
	suite.slashingKeeper.EXPECT().SlashWithInfractionReason(
		gomock.Any(), newConsAddr, fraction, int64(100), int64(5)-sdk.ValidatorUpdateDelay, stakingtypes.Infraction_INFRACTION_DOUBLE_SIGN,
	).Return(nil)
	suite.slashingKeeper.EXPECT().Jail(gomock.Any(), newConsAddr).Return(nil)
	suite.slashingKeeper.EXPECT().JailUntil(gomock.Any(), newConsAddr, types.DoubleSignJailEndTime).Return(nil)
	suite.slashingKeeper.EXPECT().Tombstone(gomock.Any(), newConsAddr).Return(nil)

	suite.Require().NoError(suite.evidenceKeeper.HandleEquivocationEvidence(ctx, evidence))
}

// TestHandleEquivocationEvidenceStakingError verifies that errors other than
// ErrNoValidatorFound from the staking keeper still propagate.
func (suite *KeeperTestSuite) TestHandleEquivocationEvidenceStakingError() {
	pk := ed25519.GenPrivKey()
	evidence := &types.Equivocation{
		Height:           1,
		Power:            100,
		Time:             time.Now().UTC(),
		ConsensusAddress: sdk.ConsAddress(pk.PubKey().Address().Bytes()).String(),
	}

	suite.stakingKeeper.EXPECT().ConsensusAddressCodec().Return(address.NewBech32Codec(sdk.Bech32PrefixConsAddr)).AnyTimes()
	suite.stakingKeeper.EXPECT().ValidatorByConsAddr(gomock.Any(), gomock.Any()).Return(stakingtypes.Validator{}, errors.New("boom"))

	err := suite.evidenceKeeper.HandleEquivocationEvidence(suite.ctx, evidence)
	suite.Require().ErrorContains(err, "boom")
}
