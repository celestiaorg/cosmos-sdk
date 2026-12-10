package simapp

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtcrypto "github.com/cometbft/cometbft/crypto"
	cmted25519 "github.com/cometbft/cometbft/crypto/ed25519"
	cryptoenc "github.com/cometbft/cometbft/crypto/encoding"
	cmtmldsa65 "github.com/cometbft/cometbft/crypto/mldsa65"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/log"
	sdkmath "cosmossdk.io/math"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptocodec "github.com/cosmos/cosmos-sdk/crypto/codec"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	"github.com/cosmos/cosmos-sdk/x/staking"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// genesisValidators is the number of power-1 validators the chain starts with.
// Five of them keep more than two thirds of the power when a test validator
// of power up to 2 is absent or removed.
const genesisValidators = 5

var bothKeyTypes = []string{cmttypes.ABCIPubKeyTypeEd25519, cmtmldsa65.KeyType}

// consChain drives a SimApp one block at a time and keeps the validator sets
// the way celestia-core's state.updateState does: the updates block h returns
// are applied to the set that signs block h+2. Every block is committed with
// signatures from the set that owns it and verified against that set, so a
// test fails if the app and the consensus engine disagree about who signs.
type consChain struct {
	t   *testing.T
	app *SimApp

	vals     *cmttypes.ValidatorSet // signs the next block
	nextVals *cmttypes.ValidatorSet // signs the block after it

	signers map[string]cmttypes.PrivValidator // by consensus address
	absent  map[string]bool                   // addresses that skip the next commit

	lastCommit abci.CommitInfo
	evidence   []abci.Misbehavior // delivered with the next block
	now        time.Time
	blockTimes map[int64]time.Time

	initialHeight int64 // first height after a restart
}

func newConsChain(t *testing.T, pubKeyTypes []string, accounts ...*secp256k1.PrivKey) *consChain {
	t.Helper()

	c := &consChain{
		t:          t,
		signers:    map[string]cmttypes.PrivValidator{},
		absent:     map[string]bool{},
		now:        time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC),
		blockTimes: map[int64]time.Time{},
	}

	cmtVals := make([]*cmttypes.Validator, genesisValidators)
	signingInfos := make([]slashingtypes.SigningInfo, genesisValidators)
	for i := range cmtVals {
		pv := cmttypes.NewMockPV()
		pk, err := pv.GetPubKey()
		require.NoError(t, err)
		cmtVals[i] = cmttypes.NewValidator(pk, 1)
		c.signers[string(pk.Address())] = pv

		consAddr := sdk.ConsAddress(pk.Address())
		signingInfos[i] = slashingtypes.SigningInfo{
			Address:              consAddr.String(),
			ValidatorSigningInfo: slashingtypes.NewValidatorSigningInfo(consAddr, 0, 0, time.Unix(0, 0), false, 0),
		}
	}
	valSet := cmttypes.NewValidatorSet(cmtVals)

	genAccs := make([]authtypes.GenesisAccount, len(accounts))
	balances := make([]banktypes.Balance, len(accounts))
	for i, priv := range accounts {
		acc := authtypes.NewBaseAccount(priv.PubKey().Address().Bytes(), priv.PubKey(), uint64(i), 0)
		genAccs[i] = acc
		balances[i] = banktypes.Balance{
			Address: acc.GetAddress().String(),
			Coins:   sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, sdk.DefaultPowerReduction.MulRaw(1000))),
		}
	}

	app, genesisState := setup(true, 5)
	genesisState, err := simtestutil.GenesisStateWithValSet(app.AppCodec(), genesisState, valSet, genAccs, balances...)
	require.NoError(t, err)

	// The helper funds the bonded pool for one validator only.
	var bankGenesis banktypes.GenesisState
	app.AppCodec().MustUnmarshalJSON(genesisState[banktypes.ModuleName], &bankGenesis)
	bondedPool := authtypes.NewModuleAddress(stakingtypes.BondedPoolName).String()
	for i, balance := range bankGenesis.Balances {
		if balance.Address == bondedPool {
			bankGenesis.Balances[i].Coins = sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, sdk.DefaultPowerReduction.MulRaw(genesisValidators)))
		}
	}
	genesisState[banktypes.ModuleName] = app.AppCodec().MustMarshalJSON(&bankGenesis)

	// Validators that start bonded never pass through the bonding hook, so
	// give them the signing info a LastCommit vote needs.
	var slashingGenesis slashingtypes.GenesisState
	app.AppCodec().MustUnmarshalJSON(genesisState[slashingtypes.ModuleName], &slashingGenesis)
	slashingGenesis.SigningInfos = signingInfos
	genesisState[slashingtypes.ModuleName] = app.AppCodec().MustMarshalJSON(&slashingGenesis)

	// No inflation, so the supply moves only when something is burned.
	var mintGenesis minttypes.GenesisState
	app.AppCodec().MustUnmarshalJSON(genesisState[minttypes.ModuleName], &mintGenesis)
	mintGenesis.Minter.Inflation = sdkmath.LegacyZeroDec()
	mintGenesis.Params.InflationMax = sdkmath.LegacyZeroDec()
	mintGenesis.Params.InflationMin = sdkmath.LegacyZeroDec()
	mintGenesis.Params.InflationRateChange = sdkmath.LegacyZeroDec()
	genesisState[minttypes.ModuleName] = app.AppCodec().MustMarshalJSON(&mintGenesis)

	stateBytes, err := json.Marshal(genesisState)
	require.NoError(t, err)

	cp := *simtestutil.DefaultConsensusParams
	cp.Validator = &cmtproto.ValidatorParams{PubKeyTypes: pubKeyTypes}
	_, err = app.InitChain(&abci.RequestInitChain{
		Time:            c.now,
		ConsensusParams: &cp,
		AppStateBytes:   stateBytes,
	})
	require.NoError(t, err)

	c.app = app
	c.vals = valSet
	c.nextVals = valSet.CopyIncrementProposerPriority(1)
	c.block()
	return c
}

// block finalizes and commits one block carrying txs, has the owning validator
// set sign it, and advances the validator sets by one height.
func (c *consChain) block(txs ...[]byte) *abci.ResponseFinalizeBlock {
	c.t.Helper()

	height := max(c.app.LastBlockHeight()+1, c.initialHeight)
	c.now = c.now.Add(time.Second)
	c.blockTimes[height] = c.now

	res, err := c.app.FinalizeBlock(&abci.RequestFinalizeBlock{
		Height:             height,
		Time:               c.now,
		Txs:                txs,
		DecidedLastCommit:  c.lastCommit,
		Misbehavior:        c.evidence,
		ProposerAddress:    c.vals.GetProposer().Address,
		NextValidatorsHash: c.nextVals.Hash(),
	})
	require.NoError(c.t, err)
	_, err = c.app.Commit()
	require.NoError(c.t, err)
	slashed := len(c.evidence) > 0
	c.evidence = nil

	c.lastCommit = c.commit(height)

	updates, err := cmttypes.PB2TM.ValidatorUpdates(res.ValidatorUpdates)
	require.NoError(c.t, err)
	next := c.nextVals.Copy()
	require.NoError(c.t, next.UpdateWithChangeSet(updates), "celestia-core rejected the updates of height %d: %v", height, res.ValidatorUpdates)
	next.IncrementProposerPriority(1)
	c.vals, c.nextVals = c.nextVals, next
	c.requireHistoricalInfo(height, !slashed)

	return res
}

// restart starts a new chain at initialHeight from an export, the way
// celestia-core starts one from a genesis file.
func (c *consChain) restart(exported servertypes.ExportedApp, initialHeight int64) {
	c.t.Helper()

	vals := make([]*cmttypes.Validator, len(exported.Validators))
	updates := make([]abci.ValidatorUpdate, len(exported.Validators))
	for i, v := range exported.Validators {
		vals[i] = cmttypes.NewValidator(v.PubKey, v.Power)
		updates[i] = cmttypes.TM2PB.ValidatorUpdate(vals[i])
	}
	app := NewSimApp(log.NewNopLogger(), dbm.NewMemDB(), nil, true, simtestutil.NewAppOptionsWithFlagHome(c.t.TempDir()))
	_, err := app.InitChain(&abci.RequestInitChain{
		Time:            c.now,
		Validators:      updates,
		ConsensusParams: &exported.ConsensusParams,
		AppStateBytes:   exported.AppState,
		InitialHeight:   initialHeight,
	})
	require.NoError(c.t, err)

	valSet := cmttypes.NewValidatorSet(vals)
	c.app, c.initialHeight = app, initialHeight
	c.vals, c.nextVals = valSet, valSet.CopyIncrementProposerPriority(1)
	c.lastCommit = abci.CommitInfo{}
}

// requireHistoricalInfo checks that the staking snapshot taken at height
// describes the validator set that signs height+1, as its consumers assume.
// Evidence is slashed before the snapshot is taken but reaches the consensus
// engine a block later, so for such a block only the keys are compared.
func (c *consChain) requireHistoricalInfo(height int64, comparePower bool) {
	c.t.Helper()

	info, err := c.app.StakingKeeper.GetHistoricalInfo(c.ctx(), height)
	require.NoError(c.t, err)
	vals := make([]*cmttypes.Validator, len(info.Valset))
	for i, val := range info.Valset {
		pk, err := val.CmtConsPublicKey()
		require.NoError(c.t, err)
		cmtPk, err := cryptoenc.PubKeyFromProto(pk)
		require.NoError(c.t, err)
		vals[i] = cmttypes.NewValidator(cmtPk, val.ConsensusPower(sdk.DefaultPowerReduction))
	}
	require.Len(c.t, vals, c.vals.Size())
	for _, val := range vals {
		require.True(c.t, c.vals.HasAddress(val.Address), "historical info at height %d names a key that does not sign height %d", height, height+1)
	}
	if comparePower {
		require.Equal(c.t, c.vals.Hash(), cmttypes.NewValidatorSet(vals).Hash(),
			"historical info at height %d does not match the validator set of height %d", height, height+1)
	}
}

// commit signs a precommit for height with every validator of the current set
// that is not marked absent, verifies the commit against the set, and returns
// it in the form the next block receives.
func (c *consChain) commit(height int64) abci.CommitInfo {
	c.t.Helper()

	blockID := cmttypes.BlockID{
		Hash:          cmtcrypto.CRandBytes(32),
		PartSetHeader: cmttypes.PartSetHeader{Total: 1, Hash: cmtcrypto.CRandBytes(32)},
	}
	voteSet := cmttypes.NewExtendedVoteSet("", height, 0, cmtproto.PrecommitType, c.vals)
	info := abci.CommitInfo{Votes: make([]abci.VoteInfo, len(c.vals.Validators))}

	for i, val := range c.vals.Validators {
		info.Votes[i] = abci.VoteInfo{
			Validator:   abci.Validator{Address: val.Address, Power: val.VotingPower},
			BlockIdFlag: cmtproto.BlockIDFlagAbsent,
		}
		if c.absent[string(val.Address)] {
			continue
		}

		pv, ok := c.signers[string(val.Address)]
		require.True(c.t, ok, "height %d: no key for validator %X of the signing set", height, val.Address)
		vote, err := cmttypes.MakeVote(pv, "", int32(i), height, 0, cmtproto.PrecommitType, blockID, c.now)
		require.NoError(c.t, err)
		added, err := voteSet.AddVote(vote)
		require.NoError(c.t, err)
		require.True(c.t, added)
		info.Votes[i].BlockIdFlag = cmtproto.BlockIDFlagCommit
	}

	commit := voteSet.MakeExtendedCommit(cmttypes.ABCIParams{VoteExtensionsEnableHeight: 1}).ToCommit()
	require.NoError(c.t, c.vals.VerifyCommit("", blockID, height, commit))
	return info
}

// ctx reads committed state.
func (c *consChain) ctx() sdk.Context {
	return c.app.NewUncachedContext(false, cmtproto.Header{Height: c.app.LastBlockHeight(), Time: c.now})
}

// tx signs msgs with priv, seqOffset sequences ahead of the committed one, and
// checks that the encoded bytes survive CheckTx without bringing the node down.
func (c *consChain) tx(priv *secp256k1.PrivKey, seqOffset uint64, msgs ...sdk.Msg) []byte {
	c.t.Helper()

	account := c.app.AccountKeeper.GetAccount(c.ctx(), sdk.AccAddress(priv.PubKey().Address()))
	require.NotNil(c.t, account)
	txCfg := c.app.TxConfig()
	tx, err := simtestutil.GenSignedMockTx(
		rand.New(rand.NewSource(1)), txCfg, msgs,
		sdk.NewCoins(sdk.NewInt64Coin(sdk.DefaultBondDenom, 0)), simtestutil.DefaultGenTxGas,
		"", []uint64{account.GetAccountNumber()}, []uint64{account.GetSequence() + seqOffset}, priv,
	)
	require.NoError(c.t, err)
	bz, err := txCfg.TxEncoder()(tx)
	require.NoError(c.t, err)

	_, err = c.app.CheckTx(&abci.RequestCheckTx{Tx: bz, Type: abci.CheckTxType_New})
	require.NoError(c.t, err)
	return bz
}

// newSigner registers a consensus key with the chain and returns its SDK form.
func (c *consChain) newSigner(priv cmtcrypto.PrivKey) cryptotypes.PubKey {
	c.t.Helper()

	pv := cmttypes.NewMockPVWithParams(priv, false, false)
	c.signers[string(priv.PubKey().Address())] = pv
	pk, err := cryptocodec.FromCmtPubKeyInterface(priv.PubKey())
	require.NoError(c.t, err)
	return pk
}

func (c *consChain) newEd25519() cryptotypes.PubKey {
	return c.newSigner(cmted25519.GenPrivKey())
}

func (c *consChain) newMlDsa65() cryptotypes.PubKey {
	c.t.Helper()
	priv, err := cmtmldsa65.GenPrivKey()
	require.NoError(c.t, err)
	return c.newSigner(priv)
}

func operatorOf(priv *secp256k1.PrivKey) sdk.ValAddress {
	return sdk.ValAddress(priv.PubKey().Address())
}

func createValidatorMsg(t *testing.T, operator *secp256k1.PrivKey, pk cryptotypes.PubKey, tokens sdkmath.Int) *stakingtypes.MsgCreateValidator {
	t.Helper()
	msg, err := stakingtypes.NewMsgCreateValidator(
		operatorOf(operator).String(), pk, sdk.NewCoin(sdk.DefaultBondDenom, tokens),
		stakingtypes.Description{Moniker: "rotating"},
		stakingtypes.NewCommissionRates(sdkmath.LegacyNewDecWithPrec(5, 1), sdkmath.LegacyNewDecWithPrec(5, 1), sdkmath.LegacyZeroDec()),
		sdkmath.OneInt(),
	)
	require.NoError(t, err)
	return msg
}

func rotateMsg(t *testing.T, operator *secp256k1.PrivKey, pk cryptotypes.PubKey) *stakingtypes.MsgRotateConsPubKey {
	t.Helper()
	msg, err := stakingtypes.NewMsgRotateConsPubKey(operatorOf(operator).String(), pk)
	require.NoError(t, err)
	return msg
}

// createValidator bonds a validator of the given power under pk and runs the
// chain until its key signs blocks.
func (c *consChain) createValidator(operator *secp256k1.PrivKey, pk cryptotypes.PubKey, power int64) {
	c.t.Helper()

	res := c.block(c.tx(operator, 0, createValidatorMsg(c.t, operator, pk, sdk.DefaultPowerReduction.MulRaw(power))))
	requireTxOK(c.t, res)
	c.block()
	require.True(c.t, c.vals.HasAddress(pk.Address()))
	// One more block, so the validator has a signature on record.
	c.block()
	c.block()
}

func requireTxOK(t *testing.T, res *abci.ResponseFinalizeBlock) {
	t.Helper()
	for _, txRes := range res.TxResults {
		require.Zero(t, txRes.Code, txRes.Log)
	}
}

// requireUpdates checks that updates are exactly the given key/power pairs, in
// order.
func requireUpdates(t *testing.T, updates []abci.ValidatorUpdate, want ...any) {
	t.Helper()

	require.Len(t, updates, len(want)/2, "%v", updates)
	for i, update := range updates {
		pk, err := cryptocodec.FromCmtProtoPublicKey(update.PubKey)
		require.NoError(t, err)
		require.True(t, pk.Equals(want[2*i].(cryptotypes.PubKey)), "update %d names the wrong key: %v", i, updates)
		require.Equal(t, int64(want[2*i+1].(int)), update.Power, "update %d: %v", i, updates)
	}
}

func (c *consChain) validator(operator *secp256k1.PrivKey) stakingtypes.Validator {
	c.t.Helper()
	val, err := c.app.StakingKeeper.GetValidator(c.ctx(), operatorOf(operator))
	require.NoError(c.t, err)
	return val
}

// requireLiveKey checks that pk is the validator's key everywhere the SDK
// keeps one: the validator record, the consensus address index and slashing.
func (c *consChain) requireLiveKey(operator *secp256k1.PrivKey, pk cryptotypes.PubKey) {
	c.t.Helper()

	consPk, err := c.validator(operator).ConsPubKey()
	require.NoError(c.t, err)
	require.True(c.t, consPk.Equals(pk))

	byCons, err := c.app.StakingKeeper.GetValidatorByConsAddr(c.ctx(), sdk.GetConsAddress(pk))
	require.NoError(c.t, err)
	require.Equal(c.t, operatorOf(operator).String(), byCons.OperatorAddress)

	require.True(c.t, c.app.SlashingKeeper.HasValidatorSigningInfo(c.ctx(), sdk.GetConsAddress(pk)))
	slashingPk, err := c.app.SlashingKeeper.GetPubkey(c.ctx(), pk.Address())
	require.NoError(c.t, err)
	require.True(c.t, slashingPk.Equals(pk))
}

// requireNoLiveKey checks that pk is no validator's live key.
func (c *consChain) requireNoLiveKey(pk cryptotypes.PubKey) {
	c.t.Helper()

	_, err := c.app.StakingKeeper.GetValidatorByConsAddr(c.ctx(), sdk.GetConsAddress(pk))
	require.ErrorIs(c.t, err, stakingtypes.ErrNoValidatorFound)
	require.False(c.t, c.app.SlashingKeeper.HasValidatorSigningInfo(c.ctx(), sdk.GetConsAddress(pk)))
	_, err = c.app.SlashingKeeper.GetPubkey(c.ctx(), pk.Address())
	require.Error(c.t, err)
	require.Empty(c.t, c.missedBlocks(pk))
}

func (c *consChain) missedBlocks(pk cryptotypes.PubKey) []int64 {
	c.t.Helper()
	var missed []int64
	require.NoError(c.t, c.app.SlashingKeeper.IterateMissedBlockBitmap(c.ctx(), sdk.GetConsAddress(pk), func(index int64, isMissed bool) bool {
		if isMissed {
			missed = append(missed, index)
		}
		return false
	}))
	return missed
}

func (c *consChain) supply() sdkmath.Int {
	return c.app.BankKeeper.GetSupply(c.ctx(), sdk.DefaultBondDenom).Amount
}

func (c *consChain) balance(priv *secp256k1.PrivKey) sdkmath.Int {
	return c.app.BankKeeper.GetBalance(c.ctx(), sdk.AccAddress(priv.PubKey().Address()), sdk.DefaultBondDenom).Amount
}

// rotate runs a rotation from oldPk to newPk through its whole timeline and
// returns H, the height that executed the transaction.
func (c *consChain) rotate(operator *secp256k1.PrivKey, newPk cryptotypes.PubKey) int64 {
	c.t.Helper()

	requireTxOK(c.t, c.block(c.tx(operator, 0, rotateMsg(c.t, operator, newPk))))
	h := c.app.LastBlockHeight()
	c.block()
	c.block()
	c.block()
	c.requireLiveKey(operator, newPk)
	return h
}

// TestConsKeyRotationTimeline walks one rotation from Ed25519 to ML-DSA-65
// height by height: the old key signs through H+1, the new key signs from H+2,
// and the SDK swaps its own records at the end of H+2, after BeginBlock has
// handled the old key's last commit.
func TestConsKeyRotationTimeline(t *testing.T) {
	operator := secp256k1.GenPrivKey()
	c := newConsChain(t, bothKeyTypes, operator)

	oldPk := c.newEd25519()
	c.createValidator(operator, oldPk, 2)

	// Miss one block, so there is downtime state that must follow the key.
	c.absent[string(oldPk.Address())] = true
	c.block()
	delete(c.absent, string(oldPk.Address()))
	c.block()

	infoBefore, err := c.app.SlashingKeeper.GetValidatorSigningInfo(c.ctx(), sdk.GetConsAddress(oldPk))
	require.NoError(t, err)
	require.Equal(t, int64(1), infoBefore.MissedBlocksCounter)
	missedBefore := c.missedBlocks(oldPk)
	require.Len(t, missedBefore, 1)

	valBefore := c.validator(operator)
	delegationBefore, err := c.app.StakingKeeper.GetDelegation(c.ctx(), sdk.AccAddress(operatorOf(operator)), operatorOf(operator))
	require.NoError(t, err)
	supplyBefore, balanceBefore := c.supply(), c.balance(operator)
	fee, err := c.app.StakingKeeper.KeyRotationFee(c.ctx())
	require.NoError(t, err)

	newPk := c.newMlDsa65()

	// H: the transaction runs under the old key.
	res := c.block(c.tx(operator, 0, rotateMsg(t, operator, newPk)))
	requireTxOK(t, res)
	h := c.app.LastBlockHeight()
	requireUpdates(t, res.ValidatorUpdates, oldPk, 0, newPk, 2)

	require.Equal(t, supplyBefore.Sub(fee.Amount), c.supply())
	require.Equal(t, balanceBefore.Sub(fee.Amount), c.balance(operator))
	feePool := c.app.AccountKeeper.GetModuleAddress(stakingtypes.KeyRotationFeePoolName)
	require.True(t, c.app.BankKeeper.GetAllBalances(c.ctx(), feePool).IsZero())

	c.requireLiveKey(operator, oldPk)
	require.True(t, c.vals.HasAddress(oldPk.Address()), "the old key signs H+1")
	require.False(t, c.vals.HasAddress(newPk.Address()))

	// H+1: still the old key, in consensus and in the SDK.
	res = c.block()
	require.Equal(t, h+1, c.app.LastBlockHeight())
	require.Empty(t, res.ValidatorUpdates)
	c.requireLiveKey(operator, oldPk)
	require.False(t, c.vals.HasAddress(oldPk.Address()))
	_, newVal := c.vals.GetByAddress(newPk.Address())
	require.NotNil(t, newVal, "the new key signs H+2")
	require.Equal(t, int64(2), newVal.VotingPower)

	// H+2: the new key signs. BeginBlock is handed the commit of H+1, which
	// names the old key; only EndBlock moves the SDK to the new one.
	res = c.block()
	require.Empty(t, res.ValidatorUpdates)
	var applied bool
	for _, event := range res.Events {
		applied = applied || event.Type == stakingtypes.EventTypeApplyConsPubKeyRotation
	}
	require.True(t, applied)
	c.requireLiveKey(operator, newPk)
	c.requireNoLiveKey(oldPk)

	// H+3: the commit of H+2 names the new key.
	res = c.block()
	require.Empty(t, res.ValidatorUpdates)
	c.requireLiveKey(operator, newPk)

	// Downtime state followed the key, and no vote was lost on the way.
	infoAfter, err := c.app.SlashingKeeper.GetValidatorSigningInfo(c.ctx(), sdk.GetConsAddress(newPk))
	require.NoError(t, err)
	require.Equal(t, sdk.GetConsAddress(newPk).String(), infoAfter.Address)
	require.Equal(t, int64(1), infoAfter.MissedBlocksCounter)
	require.Equal(t, infoBefore.StartHeight, infoAfter.StartHeight)
	require.Equal(t, infoBefore.IndexOffset+4, infoAfter.IndexOffset)
	require.False(t, infoAfter.Tombstoned)
	require.Equal(t, missedBefore, c.missedBlocks(newPk))

	// The validator is otherwise the one it was.
	valAfter := c.validator(operator)
	require.Equal(t, valBefore.OperatorAddress, valAfter.OperatorAddress)
	require.Equal(t, valBefore.Tokens, valAfter.Tokens)
	require.Equal(t, valBefore.DelegatorShares, valAfter.DelegatorShares)
	require.Equal(t, valBefore.Commission, valAfter.Commission)
	require.Equal(t, stakingtypes.Bonded, valAfter.Status)
	require.False(t, valAfter.Jailed)
	delegationAfter, err := c.app.StakingKeeper.GetDelegation(c.ctx(), sdk.AccAddress(operatorOf(operator)), operatorOf(operator))
	require.NoError(t, err)
	require.Equal(t, delegationBefore, delegationAfter)
	require.Equal(t, supplyBefore.Sub(fee.Amount), c.supply())
}

// TestConsKeyRotationOldKeyEquivocation delivers a double sign by the old key
// after the rotation has applied. The validator answers for it under its
// current key, at the power it had when it signed, and only once.
func TestConsKeyRotationOldKeyEquivocation(t *testing.T) {
	operator := secp256k1.GenPrivKey()
	c := newConsChain(t, bothKeyTypes, operator)

	oldPk := c.newEd25519()
	c.createValidator(operator, oldPk, 2)
	newPk := c.newMlDsa65()
	h := c.rotate(operator, newPk)

	misbehavior := abci.Misbehavior{
		Type:             abci.MisbehaviorType_DUPLICATE_VOTE,
		Validator:        abci.Validator{Address: oldPk.Address(), Power: 2},
		Height:           h + 1,
		Time:             c.blockTimes[h+1],
		TotalVotingPower: genesisValidators + 2,
	}

	tokensBefore, supplyBefore := c.validator(operator).Tokens, c.supply()
	fraction, err := c.app.SlashingKeeper.SlashFractionDoubleSign(c.ctx())
	require.NoError(t, err)
	slashed := fraction.MulInt(sdk.DefaultPowerReduction.MulRaw(2)).TruncateInt()
	require.True(t, slashed.IsPositive())

	c.evidence = []abci.Misbehavior{misbehavior}
	res := c.block()
	requireUpdates(t, res.ValidatorUpdates, newPk, 0)

	val := c.validator(operator)
	require.True(t, val.Jailed)
	require.Equal(t, tokensBefore.Sub(slashed), val.Tokens)
	require.Equal(t, supplyBefore.Sub(slashed), c.supply())
	require.True(t, c.app.SlashingKeeper.IsTombstoned(c.ctx(), sdk.GetConsAddress(newPk)))
	c.requireNoLiveKey(oldPk)

	// The same evidence again changes nothing.
	c.evidence = []abci.Misbehavior{misbehavior}
	res = c.block()
	require.Empty(t, res.ValidatorUpdates)
	require.Equal(t, tokensBefore.Sub(slashed), c.validator(operator).Tokens)
	require.Equal(t, supplyBefore.Sub(slashed), c.supply())

	// A jailed validator cannot rotate, and is not charged for trying.
	balanceBefore := c.balance(operator)
	res = c.block(c.tx(operator, 0, rotateMsg(t, operator, c.newEd25519())))
	require.NotZero(t, res.TxResults[0].Code)
	require.Contains(t, res.TxResults[0].Log, "validator is jailed")
	require.Equal(t, balanceBefore, c.balance(operator))

	c.block()
	c.block()
	require.False(t, c.vals.HasAddress(newPk.Address()))
	require.False(t, c.vals.HasAddress(oldPk.Address()))
}

// TestConsKeyRotationWithPowerChanges changes the rotating validator's power
// or status at H and at H+1. Each batch of updates has to be one celestia-core
// accepts: it never removes a key the engine has not seen, never adds the old
// key back, and never names a validator twice.
func TestConsKeyRotationWithPowerChanges(t *testing.T) {
	type env struct {
		c        *consChain
		operator *secp256k1.PrivKey
		oldPk    cryptotypes.PubKey
		newPk    cryptotypes.PubKey
	}
	setup := func(t *testing.T, power int64) env {
		t.Helper()
		operator := secp256k1.GenPrivKey()
		c := newConsChain(t, bothKeyTypes, operator)
		oldPk := c.newEd25519()
		c.createValidator(operator, oldPk, power)
		return env{c: c, operator: operator, oldPk: oldPk, newPk: c.newMlDsa65()}
	}
	delegate := func(e env, power int64) sdk.Msg {
		return stakingtypes.NewMsgDelegate(
			sdk.AccAddress(operatorOf(e.operator)).String(), operatorOf(e.operator).String(),
			sdk.NewCoin(sdk.DefaultBondDenom, sdk.DefaultPowerReduction.MulRaw(power)),
		)
	}
	undelegate := func(e env, power int64) sdk.Msg {
		return stakingtypes.NewMsgUndelegate(
			sdk.AccAddress(operatorOf(e.operator)).String(), operatorOf(e.operator).String(),
			sdk.NewCoin(sdk.DefaultBondDenom, sdk.DefaultPowerReduction.MulRaw(power)),
		)
	}
	// finish runs to H+3 and checks the SDK and the engine agree on the key.
	finish := func(t *testing.T, e env, wantPower int64) {
		t.Helper()
		for range 3 {
			require.Empty(t, e.c.block().ValidatorUpdates)
		}
		require.Empty(t, e.c.block().ValidatorUpdates)

		require.False(t, e.c.vals.HasAddress(e.oldPk.Address()))
		_, cmtVal := e.c.vals.GetByAddress(e.newPk.Address())
		if wantPower == 0 {
			require.Nil(t, cmtVal)
			return
		}
		require.NotNil(t, cmtVal)
		require.Equal(t, wantPower, cmtVal.VotingPower)
		e.c.requireLiveKey(e.operator, e.newPk)
		require.Equal(t, wantPower, e.c.validator(e.operator).ConsensusPower(sdk.DefaultPowerReduction))
	}

	t.Run("delegation at H", func(t *testing.T) {
		e := setup(t, 1)
		res := e.c.block(e.c.tx(e.operator, 0, rotateMsg(t, e.operator, e.newPk)), e.c.tx(e.operator, 1, delegate(e, 1)))
		requireTxOK(t, res)
		requireUpdates(t, res.ValidatorUpdates, e.oldPk, 0, e.newPk, 2)
		finish(t, e, 2)
	})

	t.Run("delegation at H+1", func(t *testing.T) {
		e := setup(t, 1)
		res := e.c.block(e.c.tx(e.operator, 0, rotateMsg(t, e.operator, e.newPk)))
		requireUpdates(t, res.ValidatorUpdates, e.oldPk, 0, e.newPk, 1)
		res = e.c.block(e.c.tx(e.operator, 0, delegate(e, 1)))
		requireTxOK(t, res)
		requireUpdates(t, res.ValidatorUpdates, e.newPk, 2)
		finish(t, e, 2)
	})

	t.Run("undelegation at H+1", func(t *testing.T) {
		e := setup(t, 2)
		res := e.c.block(e.c.tx(e.operator, 0, rotateMsg(t, e.operator, e.newPk)))
		requireUpdates(t, res.ValidatorUpdates, e.oldPk, 0, e.newPk, 2)
		res = e.c.block(e.c.tx(e.operator, 0, undelegate(e, 1)))
		requireTxOK(t, res)
		requireUpdates(t, res.ValidatorUpdates, e.newPk, 1)
		finish(t, e, 1)
	})

	t.Run("leaves the set at H", func(t *testing.T) {
		e := setup(t, 2)
		res := e.c.block(e.c.tx(e.operator, 0, rotateMsg(t, e.operator, e.newPk)), e.c.tx(e.operator, 1, undelegate(e, 2)))
		requireTxOK(t, res)
		// The engine has never seen the new key, so only the old one goes.
		requireUpdates(t, res.ValidatorUpdates, e.oldPk, 0)
		finish(t, e, 0)
	})

	t.Run("leaves the set at H+1", func(t *testing.T) {
		e := setup(t, 2)
		res := e.c.block(e.c.tx(e.operator, 0, rotateMsg(t, e.operator, e.newPk)))
		requireUpdates(t, res.ValidatorUpdates, e.oldPk, 0, e.newPk, 2)
		res = e.c.block(e.c.tx(e.operator, 0, undelegate(e, 2)))
		requireTxOK(t, res)
		// The engine already tracks the new key, so that is the one to remove.
		requireUpdates(t, res.ValidatorUpdates, e.newPk, 0)
		finish(t, e, 0)
	})

	t.Run("slashed and jailed at H+1", func(t *testing.T) {
		e := setup(t, 2)
		res := e.c.block(e.c.tx(e.operator, 0, rotateMsg(t, e.operator, e.newPk)))
		requireUpdates(t, res.ValidatorUpdates, e.oldPk, 0, e.newPk, 2)
		h := e.c.app.LastBlockHeight()

		// The old key is still the live one when this evidence arrives.
		e.c.evidence = []abci.Misbehavior{{
			Type:             abci.MisbehaviorType_DUPLICATE_VOTE,
			Validator:        abci.Validator{Address: e.oldPk.Address(), Power: 2},
			Height:           h - 1,
			Time:             e.c.blockTimes[h-1],
			TotalVotingPower: genesisValidators + 2,
		}}
		res = e.c.block()
		requireUpdates(t, res.ValidatorUpdates, e.newPk, 0)
		require.True(t, e.c.validator(e.operator).Jailed)
		finish(t, e, 0)

		// The tombstone moved with the key.
		e.c.requireLiveKey(e.operator, e.newPk)
		require.True(t, e.c.app.SlashingKeeper.IsTombstoned(e.c.ctx(), sdk.GetConsAddress(e.newPk)))
	})

	t.Run("enters the set at H+1", func(t *testing.T) {
		operator := secp256k1.GenPrivKey()
		c := newConsChain(t, bothKeyTypes, operator)
		oldPk, newPk := c.newEd25519(), c.newMlDsa65()
		e := env{c: c, operator: operator, oldPk: oldPk, newPk: newPk}

		// Too little stake for any power: the validator exists but is unbonded.
		res := c.block(c.tx(operator, 0, createValidatorMsg(t, operator, oldPk, sdkmath.NewInt(10))))
		requireTxOK(t, res)
		require.Empty(t, res.ValidatorUpdates)

		res = c.block(c.tx(operator, 0, rotateMsg(t, operator, newPk)))
		requireTxOK(t, res)
		require.Empty(t, res.ValidatorUpdates)

		// The engine first hears of this validator under its new key.
		res = c.block(c.tx(operator, 0, delegate(e, 2)))
		requireTxOK(t, res)
		requireUpdates(t, res.ValidatorUpdates, newPk, 2)
		finish(t, e, 2)
	})

	t.Run("removed at H+1", func(t *testing.T) {
		operator := secp256k1.GenPrivKey()
		c := newConsChain(t, bothKeyTypes, operator)
		oldPk, newPk := c.newEd25519(), c.newMlDsa65()
		stake := sdk.NewCoin(sdk.DefaultBondDenom, sdkmath.NewInt(10))

		// Never bonded, so undelegating everything deletes the validator at once.
		requireTxOK(t, c.block(c.tx(operator, 0, createValidatorMsg(t, operator, oldPk, stake.Amount))))
		requireTxOK(t, c.block(c.tx(operator, 0, rotateMsg(t, operator, newPk))))
		res := c.block(c.tx(operator, 0, stakingtypes.NewMsgUndelegate(
			sdk.AccAddress(operatorOf(operator)).String(), operatorOf(operator).String(), stake,
		)))
		requireTxOK(t, res)
		require.Empty(t, res.ValidatorUpdates)
		_, err := c.app.StakingKeeper.GetValidator(c.ctx(), operatorOf(operator))
		require.ErrorIs(t, err, stakingtypes.ErrNoValidatorFound)

		// The apply height passes with no validator left to swap.
		for range 3 {
			require.Empty(t, c.block().ValidatorUpdates)
		}
		c.requireNoLiveKey(oldPk)
		c.requireNoLiveKey(newPk)
		pending, err := c.app.StakingKeeper.PendingConsKeyRotations(c.ctx())
		require.NoError(t, err)
		require.Empty(t, pending)
		locked, err := c.app.StakingKeeper.IsConsAddrLockedByRotation(c.ctx(), sdk.GetConsAddress(newPk))
		require.NoError(t, err)
		require.False(t, locked)
	})
}

// TestRotateConsPubKeyRejected sends rotations that must fail through the real
// decoder, CheckTx and FinalizeBlock. None of them may crash the node, leave
// rotation state behind or burn the rotation fee.
func TestRotateConsPubKeyRejected(t *testing.T) {
	operator, other, outsider := secp256k1.GenPrivKey(), secp256k1.GenPrivKey(), secp256k1.GenPrivKey()

	type env struct {
		c              *consChain
		pk, otherPk    cryptotypes.PubKey
		validMlDsa65Pk cryptotypes.PubKey
	}
	setup := func(t *testing.T, pubKeyTypes []string) env {
		t.Helper()
		c := newConsChain(t, pubKeyTypes, operator, other, outsider)
		e := env{c: c, pk: c.newEd25519(), otherPk: c.newEd25519(), validMlDsa65Pk: c.newMlDsa65()}
		c.createValidator(operator, e.pk, 1)
		c.createValidator(other, e.otherPk, 1)
		return e
	}
	anyOf := func(t *testing.T, typeURL string, key []byte) *codectypes.Any {
		t.Helper()
		// Every SDK key message is a single bytes field, numbered 1.
		value, err := (&secp256k1.PubKey{Key: key}).Marshal()
		require.NoError(t, err)
		return &codectypes.Any{TypeUrl: typeURL, Value: value}
	}
	mlDsa65Key := func(t *testing.T) []byte {
		t.Helper()
		priv, err := cmtmldsa65.GenPrivKey()
		require.NoError(t, err)
		return priv.PubKey().Bytes()
	}

	const (
		ed25519URL   = "/cosmos.crypto.ed25519.PubKey"
		mlDsa65URL   = "/cosmos.crypto.mldsa65.PubKey"
		secp256k1URL = "/cosmos.crypto.secp256k1.PubKey"
	)

	for _, tc := range []struct {
		name        string
		pubKeyTypes []string
		signer      *secp256k1.PrivKey
		msg         func(t *testing.T, e env) *stakingtypes.MsgRotateConsPubKey
		wantLog     string
	}{
		{
			name: "no key",
			msg: func(*testing.T, env) *stakingtypes.MsgRotateConsPubKey {
				return &stakingtypes.MsgRotateConsPubKey{ValidatorAddress: operatorOf(operator).String()}
			},
			wantLog: stakingtypes.ErrEmptyValidatorPubKey.Error(),
		},
		{
			name: "any that is not a key",
			msg: func(t *testing.T, _ env) *stakingtypes.MsgRotateConsPubKey {
				notAKey, err := codectypes.NewAnyWithValue(&sdk.Coin{Denom: "stake", Amount: sdkmath.OneInt()})
				require.NoError(t, err)
				return &stakingtypes.MsgRotateConsPubKey{ValidatorAddress: operatorOf(operator).String(), NewPubkey: notAKey}
			},
			wantLog: "tx parse error",
		},
		{
			name: "truncated ml-dsa-65 key",
			msg: func(t *testing.T, _ env) *stakingtypes.MsgRotateConsPubKey {
				key := mlDsa65Key(t)
				return &stakingtypes.MsgRotateConsPubKey{ValidatorAddress: operatorOf(operator).String(), NewPubkey: anyOf(t, mlDsa65URL, key[:len(key)-1])}
			},
			wantLog: "invalid pubkey",
		},
		{
			name: "oversized ml-dsa-65 key",
			msg: func(t *testing.T, _ env) *stakingtypes.MsgRotateConsPubKey {
				return &stakingtypes.MsgRotateConsPubKey{ValidatorAddress: operatorOf(operator).String(), NewPubkey: anyOf(t, mlDsa65URL, append(mlDsa65Key(t), 0))}
			},
			wantLog: "invalid pubkey",
		},
		{
			name: "empty ml-dsa-65 key",
			msg: func(t *testing.T, _ env) *stakingtypes.MsgRotateConsPubKey {
				return &stakingtypes.MsgRotateConsPubKey{ValidatorAddress: operatorOf(operator).String(), NewPubkey: anyOf(t, mlDsa65URL, nil)}
			},
			wantLog: "invalid pubkey",
		},
		{
			name: "ed25519 key of the wrong length",
			msg: func(t *testing.T, _ env) *stakingtypes.MsgRotateConsPubKey {
				return &stakingtypes.MsgRotateConsPubKey{ValidatorAddress: operatorOf(operator).String(), NewPubkey: anyOf(t, ed25519URL, make([]byte, 31))}
			},
			wantLog: "invalid pubkey",
		},
		{
			name: "key type consensus does not support",
			msg: func(t *testing.T, _ env) *stakingtypes.MsgRotateConsPubKey {
				return &stakingtypes.MsgRotateConsPubKey{ValidatorAddress: operatorOf(operator).String(), NewPubkey: anyOf(t, secp256k1URL, secp256k1.GenPrivKey().PubKey().Bytes())}
			},
			wantLog: stakingtypes.ErrValidatorPubKeyTypeNotSupported.Error(),
		},
		{
			name:        "ml-dsa-65 before it is allowed",
			pubKeyTypes: simtestutil.DefaultConsensusParams.Validator.PubKeyTypes,
			msg: func(t *testing.T, e env) *stakingtypes.MsgRotateConsPubKey {
				return rotateMsg(t, operator, e.validMlDsa65Pk)
			},
			wantLog: stakingtypes.ErrValidatorPubKeyTypeNotSupported.Error(),
		},
		{
			name:   "signed by another account",
			signer: other,
			msg: func(t *testing.T, e env) *stakingtypes.MsgRotateConsPubKey {
				return rotateMsg(t, operator, e.validMlDsa65Pk)
			},
			wantLog: "pubKey does not match signer address",
		},
		{
			name:   "not a validator",
			signer: outsider,
			msg: func(t *testing.T, e env) *stakingtypes.MsgRotateConsPubKey {
				return rotateMsg(t, outsider, e.validMlDsa65Pk)
			},
			wantLog: stakingtypes.ErrNoValidatorFound.Error(),
		},
		{
			name: "malformed validator address",
			msg: func(t *testing.T, e env) *stakingtypes.MsgRotateConsPubKey {
				msg := rotateMsg(t, operator, e.validMlDsa65Pk)
				msg.ValidatorAddress = "not-an-address"
				return msg
			},
			wantLog: "decoding bech32 failed",
		},
		{
			name: "its own current key",
			msg: func(t *testing.T, e env) *stakingtypes.MsgRotateConsPubKey {
				return rotateMsg(t, operator, e.pk)
			},
			wantLog: stakingtypes.ErrConsensusPubKeyAlreadyUsedForValidator.Error(),
		},
		{
			name: "another validator's key",
			msg: func(t *testing.T, e env) *stakingtypes.MsgRotateConsPubKey {
				return rotateMsg(t, operator, e.otherPk)
			},
			wantLog: stakingtypes.ErrConsensusPubKeyAlreadyUsedForValidator.Error(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pubKeyTypes := tc.pubKeyTypes
			if pubKeyTypes == nil {
				pubKeyTypes = bothKeyTypes
			}
			e := setup(t, pubKeyTypes)
			signer := tc.signer
			if signer == nil {
				signer = operator
			}
			supplyBefore, balanceBefore := e.c.supply(), e.c.balance(operator)

			// The message is signed and encoded as given; the node has to cope
			// with whatever the decoder makes of it.
			txCfg := e.c.app.TxConfig()
			account := e.c.app.AccountKeeper.GetAccount(e.c.ctx(), sdk.AccAddress(signer.PubKey().Address()))
			txBytes := signedTxBytes(t, e.c, signer, account, tc.msg(t, e))

			if _, err := txCfg.TxDecoder()(txBytes); err == nil {
				checkRes, err := e.c.app.CheckTx(&abci.RequestCheckTx{Tx: txBytes, Type: abci.CheckTxType_New})
				require.NoError(t, err)
				require.NotContains(t, checkRes.Log, "panic")
			}

			res := e.c.block(txBytes)
			require.Len(t, res.TxResults, 1)
			require.NotZero(t, res.TxResults[0].Code)
			require.Contains(t, res.TxResults[0].Log, tc.wantLog)
			require.NotContains(t, res.TxResults[0].Log, "panic")
			require.Empty(t, res.ValidatorUpdates)

			require.Equal(t, supplyBefore, e.c.supply())
			require.Equal(t, balanceBefore, e.c.balance(operator))
			rotated, err := e.c.app.StakingKeeper.HasConsKeyRotationInUnbondingWindow(e.c.ctx(), operatorOf(operator))
			require.NoError(t, err)
			require.False(t, rotated)
			e.c.requireLiveKey(operator, e.pk)

			// The chain carries on.
			require.Empty(t, e.c.block().ValidatorUpdates)
			require.Empty(t, e.c.block().ValidatorUpdates)
		})
	}
}

// signedTxBytes signs msg without asking the message whether it is valid.
func signedTxBytes(t *testing.T, c *consChain, signer *secp256k1.PrivKey, account sdk.AccountI, msg sdk.Msg) []byte {
	t.Helper()

	txCfg := c.app.TxConfig()
	tx, err := simtestutil.GenSignedMockTx(
		rand.New(rand.NewSource(1)), txCfg, []sdk.Msg{msg},
		sdk.NewCoins(sdk.NewInt64Coin(sdk.DefaultBondDenom, 0)), simtestutil.DefaultGenTxGas,
		"", []uint64{account.GetAccountNumber()}, []uint64{account.GetSequence()}, signer,
	)
	require.NoError(t, err)
	bz, err := txCfg.TxEncoder()(tx)
	require.NoError(t, err)
	return bz
}

// TestConsKeyRotationAddressLocks covers who may take a consensus address
// while a rotation is pending and after it has applied, the one rotation per
// unbonding period, and a second rotation once that period is over.
func TestConsKeyRotationAddressLocks(t *testing.T) {
	operator, other, newcomer := secp256k1.GenPrivKey(), secp256k1.GenPrivKey(), secp256k1.GenPrivKey()
	c := newConsChain(t, bothKeyTypes, operator, other, newcomer)

	keyA, otherPk := c.newEd25519(), c.newEd25519()
	c.createValidator(operator, keyA, 1)
	c.createValidator(other, otherPk, 1)

	keyB, keyC := c.newMlDsa65(), c.newMlDsa65()
	fee, err := c.app.StakingKeeper.KeyRotationFee(c.ctx())
	require.NoError(t, err)
	supplyBefore := c.supply()

	requireRejected := func(res *abci.ExecTxResult, want error) {
		t.Helper()
		require.NotZero(t, res.Code)
		require.Contains(t, res.Log, want.Error())
	}

	// One block: the rotation, a second one by the same validator, another
	// validator reaching for the pending key, and a new validator doing so.
	res := c.block(
		c.tx(operator, 0, rotateMsg(t, operator, keyB)),
		c.tx(operator, 1, rotateMsg(t, operator, keyC)),
		c.tx(other, 0, rotateMsg(t, other, keyB)),
		c.tx(newcomer, 0, createValidatorMsg(t, newcomer, keyB, sdk.DefaultPowerReduction)),
	)
	require.Zero(t, res.TxResults[0].Code, res.TxResults[0].Log)
	requireRejected(res.TxResults[1], stakingtypes.ErrExceedingMaxConsPubKeyRotations)
	requireRejected(res.TxResults[2], stakingtypes.ErrConsensusPubKeyInRotationHistory)
	requireRejected(res.TxResults[3], stakingtypes.ErrConsensusPubKeyInRotationHistory)
	requireUpdates(t, res.ValidatorUpdates, keyA, 0, keyB, 1)
	require.Equal(t, supplyBefore.Sub(fee.Amount), c.supply(), "only the accepted rotation pays")

	// A pending rotation is not yet history for either key.
	for _, pk := range []cryptotypes.PubKey{keyA, keyB} {
		_, err = c.app.StakingKeeper.ValidatorByHistoricalConsAddr(c.ctx(), sdk.GetConsAddress(pk))
		require.ErrorIs(t, err, stakingtypes.ErrNoValidatorFound)
	}

	c.block()
	c.block()
	c.requireLiveKey(operator, keyB)

	// Applied: the old key is history and stays reserved; the validator may
	// not rotate again yet.
	res = c.block(
		c.tx(other, 0, rotateMsg(t, other, keyA)),
		c.tx(newcomer, 0, createValidatorMsg(t, newcomer, keyA, sdk.DefaultPowerReduction)),
		c.tx(operator, 0, rotateMsg(t, operator, keyC)),
	)
	requireRejected(res.TxResults[0], stakingtypes.ErrConsensusPubKeyInRotationHistory)
	requireRejected(res.TxResults[1], stakingtypes.ErrConsensusPubKeyInRotationHistory)
	requireRejected(res.TxResults[2], stakingtypes.ErrExceedingMaxConsPubKeyRotations)
	require.Empty(t, res.ValidatorUpdates)
	require.Equal(t, supplyBefore.Sub(fee.Amount), c.supply())

	// Past the unbonding period the validator may rotate again. The evidence
	// height window is still open, so the first old key keeps its owner.
	unbondingTime, err := c.app.StakingKeeper.UnbondingTime(c.ctx())
	require.NoError(t, err)
	c.now = c.now.Add(unbondingTime)
	c.block()

	res = c.block(c.tx(operator, 0, rotateMsg(t, operator, keyC)))
	requireTxOK(t, res)
	requireUpdates(t, res.ValidatorUpdates, keyB, 0, keyC, 1)
	c.block()
	c.block()
	c.block()
	c.requireLiveKey(operator, keyC)
	c.requireNoLiveKey(keyB)
	require.Equal(t, supplyBefore.Sub(fee.Amount.MulRaw(2)), c.supply())

	for _, pk := range []cryptotypes.PubKey{keyA, keyB} {
		val, err := c.app.StakingKeeper.ValidatorByHistoricalConsAddr(c.ctx(), sdk.GetConsAddress(pk))
		require.NoError(t, err)
		require.Equal(t, operatorOf(operator).String(), val.OperatorAddress)
	}
	_, err = c.app.StakingKeeper.ValidatorByHistoricalConsAddr(c.ctx(), sdk.GetConsAddress(keyC))
	require.ErrorIs(t, err, stakingtypes.ErrNoValidatorFound)
}

// TestRotateConsPubKeyInsufficientFunds checks that a rotation the operator
// cannot pay for leaves nothing behind.
func TestRotateConsPubKeyInsufficientFunds(t *testing.T) {
	operator := secp256k1.GenPrivKey()
	c := newConsChain(t, bothKeyTypes, operator)
	pk := c.newEd25519()
	c.createValidator(operator, pk, 1)

	// Leave the operator with less than the fee.
	fee, err := c.app.StakingKeeper.KeyRotationFee(c.ctx())
	require.NoError(t, err)
	keep := fee.Amount.SubRaw(1)
	requireTxOK(t, c.block(c.tx(operator, 0, banktypes.NewMsgSend(
		sdk.AccAddress(operatorOf(operator)), authtypes.NewModuleAddress("sink"),
		sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, c.balance(operator).Sub(keep))),
	))))
	require.Equal(t, keep, c.balance(operator))
	supplyBefore := c.supply()

	newPk := c.newMlDsa65()
	res := c.block(c.tx(operator, 0, rotateMsg(t, operator, newPk)))
	require.NotZero(t, res.TxResults[0].Code)
	require.Contains(t, res.TxResults[0].Log, "insufficient funds")
	require.Empty(t, res.ValidatorUpdates)

	require.Equal(t, keep, c.balance(operator))
	require.Equal(t, supplyBefore, c.supply())
	locked, err := c.app.StakingKeeper.IsConsAddrLockedByRotation(c.ctx(), sdk.GetConsAddress(newPk))
	require.NoError(t, err)
	require.False(t, locked)
	rotated, err := c.app.StakingKeeper.HasConsKeyRotationInUnbondingWindow(c.ctx(), operatorOf(operator))
	require.NoError(t, err)
	require.False(t, rotated)

	c.block()
	c.block()
	c.requireLiveKey(operator, pk)
	require.False(t, c.vals.HasAddress(newPk.Address()))
}

// TestConsKeyRotationBondDenom runs a rotation on a chain whose bond denom is
// not the SDK default: the fee is charged and burned in that denom and the
// staking pools are left alone.
func TestConsKeyRotationBondDenom(t *testing.T) {
	defaultDenom := sdk.DefaultBondDenom
	sdk.DefaultBondDenom = "utia"
	t.Cleanup(func() { sdk.DefaultBondDenom = defaultDenom })

	operator := secp256k1.GenPrivKey()
	c := newConsChain(t, bothKeyTypes, operator)
	c.createValidator(operator, c.newEd25519(), 2)

	bondDenom, err := c.app.StakingKeeper.BondDenom(c.ctx())
	require.NoError(t, err)
	require.Equal(t, "utia", bondDenom)
	fee, err := c.app.StakingKeeper.KeyRotationFee(c.ctx())
	require.NoError(t, err)
	require.Equal(t, sdk.NewCoin("utia", stakingtypes.DefaultKeyRotationFeeAmount), fee)

	moduleBalance := func(name string) sdk.Coins {
		return c.app.BankKeeper.GetAllBalances(c.ctx(), authtypes.NewModuleAddress(name))
	}
	balanceBefore, supplyBefore := c.balance(operator), c.supply()
	bondedBefore, notBondedBefore := moduleBalance(stakingtypes.BondedPoolName), moduleBalance(stakingtypes.NotBondedPoolName)

	c.rotate(operator, c.newMlDsa65())

	require.Equal(t, balanceBefore.Sub(fee.Amount), c.balance(operator))
	require.Equal(t, supplyBefore.Sub(fee.Amount), c.supply())
	require.Empty(t, moduleBalance(stakingtypes.KeyRotationFeePoolName))
	require.Equal(t, bondedBefore, moduleBalance(stakingtypes.BondedPoolName))
	require.Equal(t, notBondedBefore, moduleBalance(stakingtypes.NotBondedPoolName))
}

// TestConsKeyRotationExportImport exports a chain that holds every kind of
// rotation record at once: two old keys of one validator, a rotation still
// waiting to apply, and the old key of a validator that has since been
// removed. The export has to validate, import and export again unchanged.
func TestConsKeyRotationExportImport(t *testing.T) {
	operator, leaver := secp256k1.GenPrivKey(), secp256k1.GenPrivKey()
	c := newConsChain(t, bothKeyTypes, operator, leaver)

	keyA, keyB, keyC := c.newEd25519(), c.newMlDsa65(), c.newMlDsa65()
	leaverOld, leaverNew := c.newEd25519(), c.newMlDsa65()
	c.createValidator(operator, keyA, 1)
	c.createValidator(leaver, leaverOld, 1)
	c.rotate(operator, keyB)
	c.rotate(leaver, leaverNew)

	requireTxOK(t, c.block(c.tx(leaver, 0, stakingtypes.NewMsgUndelegate(
		sdk.AccAddress(operatorOf(leaver)).String(), operatorOf(leaver).String(),
		sdk.NewCoin(sdk.DefaultBondDenom, sdk.DefaultPowerReduction),
	))))
	c.block()
	c.block()
	c.block()

	// Past the unbonding period the leaver is deleted and the operator may
	// rotate again; the evidence height window keeps every old key reserved.
	unbondingTime, err := c.app.StakingKeeper.UnbondingTime(c.ctx())
	require.NoError(t, err)
	c.now = c.now.Add(unbondingTime)
	c.block()
	_, err = c.app.StakingKeeper.GetValidator(c.ctx(), operatorOf(leaver))
	require.ErrorIs(t, err, stakingtypes.ErrNoValidatorFound)

	requireTxOK(t, c.block(c.tx(operator, 0, rotateMsg(t, operator, keyC))))

	stakingGenesis := func(exported servertypes.ExportedApp) stakingtypes.GenesisState {
		var appState map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(exported.AppState, &appState))
		var genesis stakingtypes.GenesisState
		require.NoError(t, c.app.AppCodec().UnmarshalJSON(appState[stakingtypes.ModuleName], &genesis))
		return genesis
	}

	exported, err := c.app.ExportAppStateAndValidators(false, nil, nil)
	require.NoError(t, err)
	genesis := stakingGenesis(exported)
	require.NoError(t, staking.ValidateGenesis(&genesis))

	owners := map[string]string{}
	for _, history := range genesis.ConsensusKeyRotationHistory {
		owners[history.OldConsensusAddress] = history.ValidatorAddress
	}
	require.Equal(t, map[string]string{
		sdk.GetConsAddress(keyA).String():      operatorOf(operator).String(),
		sdk.GetConsAddress(keyB).String():      operatorOf(operator).String(),
		sdk.GetConsAddress(leaverOld).String(): operatorOf(leaver).String(),
	}, owners)
	require.Len(t, genesis.PendingConsensusKeyRotations, 1)
	require.Equal(t, operatorOf(operator).String(), genesis.PendingConsensusKeyRotations[0].ValidatorAddress)

	validators := make([]abci.ValidatorUpdate, len(exported.Validators))
	for i, validator := range exported.Validators {
		validators[i] = cmttypes.TM2PB.ValidatorUpdate(cmttypes.NewValidator(validator.PubKey, validator.Power))
	}
	imported := NewSimApp(log.NewNopLogger(), dbm.NewMemDB(), nil, true, simtestutil.NewAppOptionsWithFlagHome(t.TempDir()))
	_, err = imported.InitChain(&abci.RequestInitChain{
		Time:            c.now,
		Validators:      validators,
		ConsensusParams: &exported.ConsensusParams,
		AppStateBytes:   exported.AppState,
		InitialHeight:   exported.Height,
	})
	require.NoError(t, err)
	// The new chain's first block announces the pending key again, and the
	// swap follows the usual two blocks later.
	applyHeight := exported.Height + stakingtypes.ConsensusUpdateDelay
	require.Equal(t, applyHeight, genesis.PendingConsensusKeyRotations[0].ApplyHeight)
	for height := exported.Height; height <= applyHeight; height++ {
		_, err = imported.FinalizeBlock(&abci.RequestFinalizeBlock{
			Height: height,
			Time:   c.now.Add(time.Duration(height-exported.Height+1) * time.Second),
		})
		require.NoError(t, err)
		_, err = imported.Commit()
		require.NoError(t, err)
	}

	// The snapshot at the first imported height describes the next block,
	// which the old key still signs. The new key signs from applyHeight on.
	hctx := imported.NewUncachedContext(false, cmtproto.Header{Height: imported.LastBlockHeight()})
	for height, want := range map[int64]cryptotypes.PubKey{exported.Height: keyB, exported.Height + 1: keyC, applyHeight: keyC} {
		info, err := imported.StakingKeeper.GetHistoricalInfo(hctx, height)
		require.NoError(t, err)
		var found bool
		for _, val := range info.Valset {
			if val.OperatorAddress != operatorOf(operator).String() {
				continue
			}
			pk, err := val.ConsPubKey()
			require.NoError(t, err)
			require.True(t, want.Equals(pk), "historical info at height %d", height)
			found = true
		}
		require.True(t, found, "operator missing from historical info at height %d", height)
	}

	reexported, err := imported.ExportAppStateAndValidators(false, nil, nil)
	require.NoError(t, err)
	regenesis := stakingGenesis(reexported)
	require.ElementsMatch(t, genesis.ConsensusKeyRotationHistory, regenesis.ConsensusKeyRotationHistory)
	require.Empty(t, regenesis.PendingConsensusKeyRotations)

	ctx := imported.NewUncachedContext(false, cmtproto.Header{Height: imported.LastBlockHeight()})
	byCons, err := imported.StakingKeeper.GetValidatorByConsAddr(ctx, sdk.GetConsAddress(keyC))
	require.NoError(t, err)
	require.Equal(t, operatorOf(operator).String(), byCons.OperatorAddress)
	for _, pk := range []cryptotypes.PubKey{keyA, keyB, leaverOld} {
		locked, err := imported.StakingKeeper.IsConsAddrLockedByRotation(ctx, sdk.GetConsAddress(pk))
		require.NoError(t, err)
		require.True(t, locked)
	}
}

// TestConsKeyRotationRestartAtLaterHeight restarts from an export taken at E
// while a rotation is pending, at E+1, at the later heights a hard fork uses,
// and at height 1 after a zero-height export. A rotation submitted at E is not
// yet effective at E+1; one submitted at E-1 is.
func TestConsKeyRotationRestartAtLaterHeight(t *testing.T) {
	run := func(t *testing.T, blocksAfterRotation int, forZeroHeight bool, gap int64) {
		operator := secp256k1.GenPrivKey()
		c := newConsChain(t, bothKeyTypes, operator)
		oldPk, newPk := c.newEd25519(), c.newMlDsa65()
		c.createValidator(operator, oldPk, 1)
		requireTxOK(t, c.block(c.tx(operator, 0, rotateMsg(t, operator, newPk))))
		for range blocksAfterRotation {
			c.block()
		}

		exported, err := c.app.ExportAppStateAndValidators(forZeroHeight, nil, nil)
		require.NoError(t, err)
		initialHeight := int64(1)
		if !forZeroHeight {
			initialHeight = c.app.LastBlockHeight() + gap
		}
		c.restart(exported, initialHeight)
		for range 4 {
			c.block()
		}
		c.requireLiveKey(operator, newPk)
		c.requireNoLiveKey(oldPk)
	}

	for _, blocksAfterRotation := range []int{0, 1} {
		for _, gap := range []int64{1, 2, 11} {
			t.Run(fmt.Sprintf("rotation at E-%d, restart at E+%d", blocksAfterRotation, gap), func(t *testing.T) {
				run(t, blocksAfterRotation, false, gap)
			})
		}
		t.Run(fmt.Sprintf("rotation at E-%d, zero-height restart", blocksAfterRotation), func(t *testing.T) {
			run(t, blocksAfterRotation, true, 0)
		})
	}
}
