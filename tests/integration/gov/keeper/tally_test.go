package keeper_test

import (
	"encoding/binary"
	"testing"

	"gotest.tools/v3/assert"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	v1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

func TestTallyNoOneVotes(t *testing.T) {
	t.Parallel()
	f := initFixture(t)

	ctx := f.ctx

	createValidators(t, f, []int64{5, 5, 5})

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", sdk.AccAddress("cosmos1ghekyjucln7y67ntx7cf27m9dpuxxemn4c8g4r"), false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes == false)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()))
}

func TestTallyNoQuorum(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	createValidators(t, f, []int64{2, 5, 0})

	addrs := simtestutil.AddTestAddrsIncremental(f.bankKeeper, f.stakingKeeper, ctx, 1, math.NewInt(10000000))

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", addrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	err = f.govKeeper.AddVote(ctx, proposalID, addrs[0], v1.NewNonSplitVoteOption(v1.OptionYes), "")
	assert.NilError(t, err)

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, _, _ := f.govKeeper.Tally(ctx, proposal)
	assert.Assert(t, passes == false)
	assert.Assert(t, burnDeposits == false)
}

func TestTallyOnlyValidatorsAllYes(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	addrs, _ := createValidators(t, f, []int64{5, 5, 5})
	tp := TestProposal

	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", addrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[0], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[1], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[2], v1.NewNonSplitVoteOption(v1.OptionYes), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyOnlyValidators51No(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	valAccAddrs, _ := createValidators(t, f, []int64{5, 6, 0})

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", valAccAddrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[0], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[1], v1.NewNonSplitVoteOption(v1.OptionNo), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, _, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes == false)
	assert.Assert(t, burnDeposits == false)
}

func TestTallyOnlyValidators51Yes(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	valAccAddrs, _ := createValidators(t, f, []int64{5, 6, 0})

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", valAccAddrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[0], v1.NewNonSplitVoteOption(v1.OptionNo), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[1], v1.NewNonSplitVoteOption(v1.OptionYes), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyOnlyValidatorsVetoed(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	valAccAddrs, _ := createValidators(t, f, []int64{6, 6, 7})

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", valAccAddrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[0], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[1], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[2], v1.NewNonSplitVoteOption(v1.OptionNoWithVeto), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes == false)
	assert.Assert(t, burnDeposits)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyOnlyValidatorsAbstainPasses(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	valAccAddrs, _ := createValidators(t, f, []int64{6, 6, 7})

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", valAccAddrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[0], v1.NewNonSplitVoteOption(v1.OptionAbstain), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[1], v1.NewNonSplitVoteOption(v1.OptionNo), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[2], v1.NewNonSplitVoteOption(v1.OptionYes), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyOnlyValidatorsAbstainFails(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	valAccAddrs, _ := createValidators(t, f, []int64{6, 6, 7})

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", valAccAddrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[0], v1.NewNonSplitVoteOption(v1.OptionAbstain), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[1], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddrs[2], v1.NewNonSplitVoteOption(v1.OptionNo), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes == false)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyOnlyValidatorsNonVoter(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	valAccAddrs, _ := createValidators(t, f, []int64{5, 6, 7})
	valAccAddr1, valAccAddr2 := valAccAddrs[0], valAccAddrs[1]

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", valAccAddrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddr1, v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, valAccAddr2, v1.NewNonSplitVoteOption(v1.OptionNo), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes == false)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyDelgatorOverride(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	addrs, valAddrs := createValidators(t, f, []int64{5, 6, 7})

	delTokens := f.stakingKeeper.TokensFromConsensusPower(ctx, 30)
	val1, found := f.stakingKeeper.GetValidator(ctx, valAddrs[0])
	assert.Assert(t, found)

	_, err := f.stakingKeeper.Delegate(ctx, addrs[4], delTokens, stakingtypes.Unbonded, val1, true)
	assert.NilError(t, err)

	f.stakingKeeper.EndBlocker(ctx)

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", addrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[1], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[2], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[3], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[4], v1.NewNonSplitVoteOption(v1.OptionNo), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes == false)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyDelgatorInherit(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	addrs, vals := createValidators(t, f, []int64{5, 6, 7})

	delTokens := f.stakingKeeper.TokensFromConsensusPower(ctx, 30)
	val3, found := f.stakingKeeper.GetValidator(ctx, vals[2])
	assert.Assert(t, found)

	_, err := f.stakingKeeper.Delegate(ctx, addrs[3], delTokens, stakingtypes.Unbonded, val3, true)
	assert.NilError(t, err)

	f.stakingKeeper.EndBlocker(ctx)

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", addrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[0], v1.NewNonSplitVoteOption(v1.OptionNo), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[1], v1.NewNonSplitVoteOption(v1.OptionNo), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[2], v1.NewNonSplitVoteOption(v1.OptionYes), ""))

	proposal, err = f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.NilError(t, err)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyDelgatorMultipleOverride(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	addrs, vals := createValidators(t, f, []int64{5, 6, 7})

	delTokens := f.stakingKeeper.TokensFromConsensusPower(ctx, 10)
	val1, found := f.stakingKeeper.GetValidator(ctx, vals[0])
	assert.Assert(t, found)
	val2, found := f.stakingKeeper.GetValidator(ctx, vals[1])
	assert.Assert(t, found)

	_, err := f.stakingKeeper.Delegate(ctx, addrs[3], delTokens, stakingtypes.Unbonded, val1, true)
	assert.NilError(t, err)
	_, err = f.stakingKeeper.Delegate(ctx, addrs[3], delTokens, stakingtypes.Unbonded, val2, true)
	assert.NilError(t, err)

	f.stakingKeeper.EndBlocker(ctx)

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", addrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[0], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[1], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[2], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[3], v1.NewNonSplitVoteOption(v1.OptionNo), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes == false)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyDelgatorMultipleInherit(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	createValidators(t, f, []int64{25, 6, 7})

	addrs, vals := createValidators(t, f, []int64{5, 6, 7})

	delTokens := f.stakingKeeper.TokensFromConsensusPower(ctx, 10)
	val2, found := f.stakingKeeper.GetValidator(ctx, vals[1])
	assert.Assert(t, found)
	val3, found := f.stakingKeeper.GetValidator(ctx, vals[2])
	assert.Assert(t, found)

	_, err := f.stakingKeeper.Delegate(ctx, addrs[3], delTokens, stakingtypes.Unbonded, val2, true)
	assert.NilError(t, err)
	_, err = f.stakingKeeper.Delegate(ctx, addrs[3], delTokens, stakingtypes.Unbonded, val3, true)
	assert.NilError(t, err)

	f.stakingKeeper.EndBlocker(ctx)

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", addrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[0], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[1], v1.NewNonSplitVoteOption(v1.OptionNo), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[2], v1.NewNonSplitVoteOption(v1.OptionNo), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes == false)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyJailedValidator(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	addrs, valAddrs := createValidators(t, f, []int64{25, 6, 7})

	delTokens := f.stakingKeeper.TokensFromConsensusPower(ctx, 10)
	val2, found := f.stakingKeeper.GetValidator(ctx, valAddrs[1])
	assert.Assert(t, found)
	val3, found := f.stakingKeeper.GetValidator(ctx, valAddrs[2])
	assert.Assert(t, found)

	_, err := f.stakingKeeper.Delegate(ctx, addrs[3], delTokens, stakingtypes.Unbonded, val2, true)
	assert.NilError(t, err)
	_, err = f.stakingKeeper.Delegate(ctx, addrs[3], delTokens, stakingtypes.Unbonded, val3, true)
	assert.NilError(t, err)

	f.stakingKeeper.EndBlocker(ctx)

	consAddr, err := val2.GetConsAddr()
	assert.NilError(t, err)
	f.stakingKeeper.Jail(ctx, sdk.ConsAddress(consAddr))

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", addrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[0], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[1], v1.NewNonSplitVoteOption(v1.OptionNo), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[2], v1.NewNonSplitVoteOption(v1.OptionNo), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes)
	assert.Assert(t, burnDeposits == false)
	assert.Assert(t, tallyResults.Equals(v1.EmptyTallyResult()) == false)
}

func TestTallyValidatorMultipleDelegations(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	ctx := f.ctx

	addrs, valAddrs := createValidators(t, f, []int64{10, 10, 10})

	delTokens := f.stakingKeeper.TokensFromConsensusPower(ctx, 10)
	val2, found := f.stakingKeeper.GetValidator(ctx, valAddrs[1])
	assert.Assert(t, found)

	_, err := f.stakingKeeper.Delegate(ctx, addrs[0], delTokens, stakingtypes.Unbonded, val2, true)
	assert.NilError(t, err)

	tp := TestProposal
	proposal, err := f.govKeeper.SubmitProposal(ctx, tp, "", "test", "description", addrs[0], false)
	assert.NilError(t, err)
	proposalID := proposal.Id
	proposal.Status = v1.StatusVotingPeriod
	f.govKeeper.SetProposal(ctx, proposal)

	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[0], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[1], v1.NewNonSplitVoteOption(v1.OptionNo), ""))
	assert.NilError(t, f.govKeeper.AddVote(ctx, proposalID, addrs[2], v1.NewNonSplitVoteOption(v1.OptionYes), ""))

	proposal, ok := f.govKeeper.Proposals.Get(ctx, proposalID)
	assert.Assert(t, ok)
	passes, burnDeposits, tallyResults, _ := f.govKeeper.Tally(ctx, proposal)

	assert.Assert(t, passes)
	assert.Assert(t, burnDeposits == false)

	expectedYes := f.stakingKeeper.TokensFromConsensusPower(ctx, 30)
	expectedAbstain := f.stakingKeeper.TokensFromConsensusPower(ctx, 0)
	expectedNo := f.stakingKeeper.TokensFromConsensusPower(ctx, 10)
	expectedNoWithVeto := f.stakingKeeper.TokensFromConsensusPower(ctx, 0)
	expectedTallyResult := v1.NewTallyResult(expectedYes, expectedAbstain, expectedNo, expectedNoWithVeto)

	assert.Assert(t, tallyResults.Equals(expectedTallyResult))
}

// TestTallyManyDelegations checks that delegations to validators that are not
// bonded change neither the tally result nor, above the size of the bonded set,
// the number of delegations that the tally reads.
func TestTallyManyDelegations(t *testing.T) {
	t.Parallel()

	f := initFixture(t)

	valAccAddrs, valAddrs := createValidators(t, f, []int64{5, 6, 7})
	voter := valAccAddrs[4]
	for i, amount := range []int64{3_000_000, 2_000_001} {
		val, err := f.stakingKeeper.GetValidator(f.ctx, valAddrs[i])
		assert.NilError(t, err)
		_, err = f.stakingKeeper.Delegate(f.ctx, voter, math.NewInt(amount), stakingtypes.Unbonded, val, true)
		assert.NilError(t, err)
	}
	_, err := f.stakingKeeper.EndBlocker(f.ctx)
	assert.NilError(t, err)

	proposal, err := f.govKeeper.SubmitProposal(f.ctx, TestProposal, "", "test", "description", voter, false)
	assert.NilError(t, err)
	proposal.Status = v1.StatusVotingPeriod
	assert.NilError(t, f.govKeeper.SetProposal(f.ctx, proposal))
	assert.NilError(t, f.govKeeper.AddVote(f.ctx, proposal.Id, valAccAddrs[0], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(f.ctx, proposal.Id, valAccAddrs[1], v1.NewNonSplitVoteOption(v1.OptionYes), ""))
	assert.NilError(t, f.govKeeper.AddVote(f.ctx, proposal.Id, voter, v1.WeightedVoteOptions{
		{Option: v1.OptionNo, Weight: "0.7"},
		{Option: v1.OptionAbstain, Weight: "0.3"},
	}, ""))

	// tally returns the result and the gas, which grows with each read.
	tally := func(notBonded uint32) (bool, v1.TallyResult, storetypes.Gas) {
		ctx, _ := f.ctx.CacheContext()
		for i := range notBonded {
			// Addresses on both sides of the bonded validators in the store.
			valAddr := make(sdk.ValAddress, 20)
			binary.BigEndian.PutUint32(valAddr[16:], i)
			valAddr[0] = byte(i % 2 * 255)
			delegation := stakingtypes.NewDelegation(voter.String(), valAddr.String(), math.LegacyOneDec())
			assert.NilError(t, f.stakingKeeper.SetDelegation(ctx, delegation))
		}
		ctx = ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
		passes, _, result, err := f.govKeeper.Tally(ctx, proposal)
		assert.NilError(t, err)
		return passes, result, ctx.GasMeter().GasConsumed()
	}

	wantPasses, want, _ := tally(0)
	assert.Equal(t, "3500000", want.NoCount[:7]) // 70% of 5,000,001
	_, _, gasFew := tally(10)
	for _, notBonded := range []uint32{1, 2, 10, 500} {
		passes, got, gas := tally(notBonded)
		assert.Equal(t, wantPasses, passes)
		assert.Assert(t, got.Equals(want), "%d delegations: got %v, want %v", notBonded, got, want)
		if notBonded > 10 {
			assert.Equal(t, gasFew, gas)
		}
	}
}
