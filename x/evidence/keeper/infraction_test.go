package keeper_test

import (
	"errors"
	"time"

	"github.com/golang/mock/gomock"

	"cosmossdk.io/math"
	"cosmossdk.io/x/evidence/types"

	"github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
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

	err := suite.evidenceKeeper.HandleEquivocationEvidence(suite.ctx, evidence)
	suite.Require().NoError(err)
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

// TestHandleEquivocationEvidenceTombstoned verifies that evidence for a
// tombstoned consensus address is ignored only when the validator is jailed.
func (suite *KeeperTestSuite) TestHandleEquivocationEvidenceTombstoned() {
	pk := ed25519.GenPrivKey().PubKey()
	consAddr := sdk.ConsAddress(pk.Address())
	evidence := &types.Equivocation{
		Height:           1,
		Power:            100,
		Time:             suite.ctx.BlockTime(),
		ConsensusAddress: consAddr.String(),
	}
	validator := func(jailed bool) stakingtypes.Validator {
		return stakingtypes.Validator{
			OperatorAddress: sdk.ValAddress(pk.Address()).String(),
			Status:          stakingtypes.Bonded,
			Jailed:          jailed,
		}
	}
	expectLookups := func(val stakingtypes.Validator) {
		suite.stakingKeeper.EXPECT().ConsensusAddressCodec().Return(address.NewBech32Codec(sdk.Bech32PrefixConsAddr)).AnyTimes()
		suite.stakingKeeper.EXPECT().ValidatorByConsAddr(gomock.Any(), consAddr).Return(val, nil)
		suite.slashingKeeper.EXPECT().GetPubkey(gomock.Any(), gomock.Any()).Return(pk, nil)
		suite.slashingKeeper.EXPECT().HasValidatorSigningInfo(gomock.Any(), consAddr).Return(true)
		suite.slashingKeeper.EXPECT().IsTombstoned(gomock.Any(), consAddr).Return(true)
	}

	suite.Run("jailed validator is ignored", func() {
		suite.SetupTest()
		expectLookups(validator(true))
		suite.Require().NoError(suite.evidenceKeeper.HandleEquivocationEvidence(suite.ctx, evidence))
		has, err := suite.evidenceKeeper.Evidences.Has(suite.ctx, evidence.Hash())
		suite.Require().NoError(err)
		suite.Require().False(has)
	})

	suite.Run("validator that is not jailed is slashed and jailed", func() {
		suite.SetupTest()
		expectLookups(validator(false))
		fraction := math.LegacyNewDecWithPrec(5, 2)
		suite.slashingKeeper.EXPECT().SlashFractionDoubleSign(gomock.Any()).Return(fraction, nil)
		suite.slashingKeeper.EXPECT().SlashWithInfractionReason(gomock.Any(), consAddr, fraction, int64(100), gomock.Any(), stakingtypes.Infraction_INFRACTION_DOUBLE_SIGN).Return(nil)
		suite.slashingKeeper.EXPECT().Jail(gomock.Any(), consAddr).Return(nil)
		suite.slashingKeeper.EXPECT().JailUntil(gomock.Any(), consAddr, types.DoubleSignJailEndTime).Return(nil)
		// Tombstone is not called: the signing info is already tombstoned.
		suite.Require().NoError(suite.evidenceKeeper.HandleEquivocationEvidence(suite.ctx, evidence))
		has, err := suite.evidenceKeeper.Evidences.Has(suite.ctx, evidence.Hash())
		suite.Require().NoError(err)
		suite.Require().True(has)
	})
}
