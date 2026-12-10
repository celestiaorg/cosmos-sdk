package keeper

import (
	"context"
	"errors"
	"fmt"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cryptoenc "github.com/cometbft/cometbft/crypto/encoding"
	gogotypes "github.com/cosmos/gogoproto/types"

	storetypes "cosmossdk.io/store/types"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptocodec "github.com/cosmos/cosmos-sdk/crypto/codec"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/staking/types"
)

// HasConsKeyRotationInUnbondingWindow returns whether the validator has
// performed a consensus key rotation inside current the unbonding window.
func (k Keeper) HasConsKeyRotationInUnbondingWindow(ctx context.Context, valAddr sdk.ValAddress) (bool, error) {
	return k.storeService.OpenKVStore(ctx).Has(types.GetValidatorConsKeyRotationKey(valAddr))
}

// IsConsAddrLockedByRotation returns whether the given consensus address is
// locked by a key rotation, either because some validator previously rotated
// away from it (and evidence for the old key can still be admitted) or because
// some validator has enqueued a pending rotation targeting it.
func (k Keeper) IsConsAddrLockedByRotation(ctx context.Context, consAddr sdk.ConsAddress) (bool, error) {
	return k.storeService.OpenKVStore(ctx).Has(types.GetRotationLockedConsAddrIndexKey(consAddr))
}

// SetRotationLockedConsAddr sets the lock record for a consensus address used
// in a key rotation.
func (k Keeper) SetRotationLockedConsAddr(
	ctx context.Context,
	consAddr sdk.ConsAddress,
	valAddr sdk.ValAddress,
	kind types.ConsAddrLockType,
) error {
	store := k.storeService.OpenKVStore(ctx)
	return store.Set(types.GetRotationLockedConsAddrIndexKey(consAddr), types.RotationLockedConsAddrIndexValue(kind, valAddr))
}

// GetRotationLockedConsAddr returns the lock record for a consensus address
// used in a key rotation.
func (k Keeper) GetRotationLockedConsAddr(
	ctx context.Context,
	consAddr sdk.ConsAddress,
) (kind types.ConsAddrLockType, valAddr sdk.ValAddress, found bool, err error) {
	store := k.storeService.OpenKVStore(ctx)
	bz, err := store.Get(types.GetRotationLockedConsAddrIndexKey(consAddr))
	if err != nil {
		return 0, nil, false, err
	}
	if bz == nil {
		return 0, nil, false, nil
	}

	kind, valAddr, err = types.ParseRotationLockedConsAddrIndexValue(bz)
	if err != nil {
		return 0, nil, false, err
	}
	return kind, valAddr, true, nil
}

// HasConsKeyRotationQueueEntry returns whether the maturity queue holds an
// entry at the given maturity for the given validator.
func (k Keeper) HasConsKeyRotationQueueEntry(ctx context.Context, maturity time.Time, valAddr sdk.ValAddress) (bool, error) {
	return k.storeService.OpenKVStore(ctx).Has(types.GetConsKeyRotationQueueKey(maturity, valAddr))
}

// HasConsKeyRotationApplyQueueEntry returns whether the apply queue holds an
// entry at the given apply height for the given validator.
func (k Keeper) HasConsKeyRotationApplyQueueEntry(ctx context.Context, applyHeight int64, valAddr sdk.ValAddress) (bool, error) {
	return k.storeService.OpenKVStore(ctx).Has(types.GetConsKeyRotationApplyQueueKey(applyHeight, valAddr))
}

// SetConsKeyRotation writes the indexes that track a pending consensus key
// rotation and sets a default rotation maturity and evidence expiration time.
func (k Keeper) SetConsKeyRotation(ctx context.Context, valAddr sdk.ValAddress, oldPubKey, newPubKey cryptotypes.PubKey) error {
	maturesAt, err := k.RotationMaturityTime(ctx)
	if err != nil {
		return err
	}

	expiresAt, err := k.RotationEvidenceExpiry(ctx, valAddr)
	if err != nil {
		return err
	}
	return k.SetConsKeyRotationWithExpirations(ctx, valAddr, oldPubKey, newPubKey, maturesAt, expiresAt)
}

// SetConsKeyRotationWithExpirations writes the indexes that track a pending
// consensus key rotation.
func (k Keeper) SetConsKeyRotationWithExpirations(
	ctx context.Context,
	valAddr sdk.ValAddress,
	oldPubKey cryptotypes.PubKey,
	newPubKey cryptotypes.PubKey,
	maturesAt time.Time,
	expiresAt types.ConsKeyEvidenceExpiry,
) error {
	oldConsAddr := sdk.ConsAddress(oldPubKey.Address())
	newConsAddr := sdk.ConsAddress(newPubKey.Address())

	store := k.storeService.OpenKVStore(ctx)

	// add to the maturity queue keyed by time so the end blocker can iterate
	// rotations by time and retire the re-rotation rate limit once a rotation
	// falls out of the current unbonding period. The value is unused; the
	// per-validator marker below carries the rate-limit state.
	if err := store.Set(types.GetConsKeyRotationQueueKey(maturesAt, valAddr), []byte{}); err != nil {
		return err
	}

	// mark this validator has having rotated (used to block future rotation
	// for this validator within the current unbonding period).
	if err := store.Set(types.GetValidatorConsKeyRotationKey(valAddr), []byte{}); err != nil {
		return err
	}

	// enqueue retirement of the old key's historical evidence lock. It is kept
	// on its own schedule, longer than the unbonding-keyed maturity queue
	// above, because equivocation evidence for the rotated-away key stays
	// admissible until both its time and its block-height windows close.
	bz, err := k.cdc.Marshal(&expiresAt)
	if err != nil {
		return err
	}
	if err := store.Set(types.GetConsKeyEvidenceExpiryQueueKey(expiresAt.ExpiryTime, oldConsAddr), bz); err != nil {
		return err
	}

	// Lock both the old and new cons addrs so that no validator can rotate to
	// either while the rotation is pending. PendingFrom protects the old addr
	// if the validator is removed before apply, but is not historical evidence
	// lookup state. PendingTo reserves the future addr. ApplyConsKeyRotation
	// changes the old lock to RotatedFrom after the validator's live cons addr
	// index moves, and ValidatorByHistoricalConsAddr only resolves that kind.
	if err := k.SetRotationLockedConsAddr(ctx, oldConsAddr, valAddr, types.ConsAddrLockPendingFrom); err != nil {
		return err
	}
	if err := k.SetRotationLockedConsAddr(ctx, newConsAddr, valAddr, types.ConsAddrLockPendingTo); err != nil {
		return err
	}

	newPubKeyBz, err := k.cdc.MarshalInterface(newPubKey)
	if err != nil {
		return err
	}

	// add the rotation to the apply queue, so the end blocker can:
	// 1. iterate the queue and emit validator power updates for rotations that
	//    are behind their apply height.
	// 2. iterate the queue and update staking state for validators who should
	//    have their rotations applied to sdk state (at apply height).
	applyHeight := rotationApplyHeight(ctx)
	return store.Set(types.GetConsKeyRotationApplyQueueKey(applyHeight, valAddr), newPubKeyBz)
}

// ApplyConsKeyRotations iterates every apply queue entry whose applyHeight has
// been reached, performs the state swap, and clears the queue entry plus the
// new addr rotation lock.
func (k Keeper) ApplyConsKeyRotations(ctx context.Context) (err error) {
	store := k.storeService.OpenKVStore(ctx)

	// iterate (-, currentHeight+1) which covers every applyHeight <= currentHeight
	currentHeight := sdk.UnwrapSDKContext(ctx).BlockHeight()
	iterator, err := store.Iterator(
		types.ConsKeyRotationApplyQueueKey,
		storetypes.PrefixEndBytes(types.GetConsKeyRotationApplyQueueHeightPrefix(currentHeight)),
	)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, iterator.Close())
	}()

	type matured struct {
		key       []byte
		valAddr   sdk.ValAddress
		newPubKey cryptotypes.PubKey
	}
	// collect first; SDK store iterators do not promise safety when keys are
	// deleted mid-iteration.
	var entries []matured
	for ; iterator.Valid(); iterator.Next() {
		keyCopy := append([]byte(nil), iterator.Key()...)
		_, valAddr, err := types.ParseConsKeyRotationApplyQueueKey(keyCopy)
		if err != nil {
			return err
		}
		var newPubKey cryptotypes.PubKey
		if err := k.cdc.UnmarshalInterface(iterator.Value(), &newPubKey); err != nil {
			return err
		}
		entries = append(entries, matured{key: keyCopy, valAddr: valAddr, newPubKey: newPubKey})
	}

	for _, e := range entries {
		if err := k.ApplyConsKeyRotation(ctx, e.valAddr, e.newPubKey); err != nil {
			return err
		}

		// the new cons addr is now the validator's live cons addr. further
		// rotations targeting it are blocked by the by cons addr lookup, so
		// release its rotation lock entry. The old cons addr entry stays
		// until the rotation matures.
		if err := store.Delete(types.GetRotationLockedConsAddrIndexKey(sdk.ConsAddress(e.newPubKey.Address()))); err != nil {
			return err
		}

		// delete the entry from the apply queue
		if err := store.Delete(e.key); err != nil {
			return err
		}
	}
	return nil
}

// ApplyConsKeyRotation swaps the validator's ConsensusPubkey to newPubKey
// and updates the byConsAddr index. Returns nil silently if the validator no
// longer exists.
func (k Keeper) ApplyConsKeyRotation(ctx context.Context, valAddr sdk.ValAddress, newPubKey cryptotypes.PubKey) error {
	validator, err := k.GetValidator(ctx, valAddr)
	if err != nil {
		// this could happen if the validator is removed (unbonds) between when
		// the rotation was enqueued, and now when we are actually applying it
		// (since there is a 2 block delay between enqueue and apply).
		if errors.Is(err, types.ErrNoValidatorFound) {
			return nil
		}
		return err
	}

	oldConsAddr, err := validator.GetConsAddr()
	if err != nil {
		return err
	}

	newAny, err := codectypes.NewAnyWithValue(newPubKey)
	if err != nil {
		return err
	}
	validator.ConsensusPubkey = newAny

	if err := k.SetValidator(ctx, validator); err != nil {
		return err
	}

	store := k.storeService.OpenKVStore(ctx)
	if err := store.Delete(types.GetValidatorByConsAddrKey(oldConsAddr)); err != nil {
		return err
	}
	if err := k.SetValidatorByConsAddr(ctx, validator); err != nil {
		return err
	}

	newConsAddr := sdk.ConsAddress(newPubKey.Address())
	if err := k.SetRotationLockedConsAddr(ctx, oldConsAddr, valAddr, types.ConsAddrLockRotatedFrom); err != nil {
		return err
	}

	if err := k.emitConsKeyRotationEvent(ctx, types.EventTypeApplyConsPubKeyRotation, valAddr, oldConsAddr, newConsAddr); err != nil {
		return err
	}

	return k.Hooks().AfterValidatorConsKeyUpdated(ctx, oldConsAddr, newConsAddr, valAddr)
}

// emitConsKeyRotationEvent emits a consensus key rotation event of the given
// type carrying the validator and old/new consensus addresses, plus any extra
// attributes.
func (k Keeper) emitConsKeyRotationEvent(
	ctx context.Context,
	event string,
	valAddr sdk.ValAddress,
	oldConsAddr sdk.ConsAddress,
	newConsAddr sdk.ConsAddress,
	attributes ...sdk.Attribute,
) error {
	valAddrStr, err := k.validatorAddressCodec.BytesToString(valAddr)
	if err != nil {
		return err
	}
	oldConsAddrStr, err := k.consensusAddressCodec.BytesToString(oldConsAddr)
	if err != nil {
		return err
	}
	newConsAddrStr, err := k.consensusAddressCodec.BytesToString(newConsAddr)
	if err != nil {
		return err
	}

	attrs := append([]sdk.Attribute{
		sdk.NewAttribute(types.AttributeKeyValidator, valAddrStr),
		sdk.NewAttribute(types.AttributeKeyOldConsAddr, oldConsAddrStr),
		sdk.NewAttribute(types.AttributeKeyNewConsAddr, newConsAddrStr),
	}, attributes...)

	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(sdk.NewEvent(event, attrs...))
	return nil
}

// PendingConsKeyRotationUpdate stores the rotation metadata needed to align
// staking-side validator updates with CometBFT's delayed key-rotation view.
type PendingConsKeyRotationUpdate struct {
	// OldPubKey is the consensus key currently stored in SDK validator state.
	OldPubKey cryptotypes.PubKey

	// NewPubKey is the pending consensus key CometBFT should track for the
	// validator once the rotation update is emitted.
	NewPubKey cryptotypes.PubKey

	// EmitHeight is the EndBlock height that should emit the old@0,new@power
	// rotation pair.
	EmitHeight int64

	// LastPower is the validator power from the last Comet-visible validator
	// set, keyed by operator address.
	LastPower int64
}

// oldAddr returns the Comet validator address for the pre-rotation key.
func (r PendingConsKeyRotationUpdate) oldAddr() string {
	return string(r.OldPubKey.Address())
}

// shouldEmitPowerUpdates returns whether the rotation should emit
// old@0,new@power at height.
func (r PendingConsKeyRotationUpdate) shouldEmitPowerUpdates(height int64) bool {
	return r.EmitHeight == height && r.LastPower > 0
}

// PendingConsKeyRotationUpdates returns rotation metadata for in-flight
// rotations whose CometBFT update has been or should be emitted by the current
// EndBlock. It must be called after ApplyConsKeyRotations so matured entries
// have already been drained.
func (k Keeper) PendingConsKeyRotationUpdates(ctx context.Context, last validatorsByAddr) (updates []PendingConsKeyRotationUpdate, err error) {
	store := k.storeService.OpenKVStore(ctx)
	currentHeight := sdk.UnwrapSDKContext(ctx).BlockHeight()

	iterator, err := store.Iterator(
		types.ConsKeyRotationApplyQueueKey,
		storetypes.PrefixEndBytes(types.ConsKeyRotationApplyQueueKey),
	)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, iterator.Close())
	}()

	for ; iterator.Valid(); iterator.Next() {
		applyHeight, valAddr, err := types.ParseConsKeyRotationApplyQueueKey(iterator.Key())
		if err != nil {
			return nil, err
		}
		emitHeight := applyHeight - types.ConsensusUpdateDelay
		// Future rotations are not visible to Comet yet. Older entries still
		// matter until applyHeight because normal staking updates must be
		// translated from the stored old key to the Comet-visible new key.
		if emitHeight > currentHeight {
			continue
		}

		validator, err := k.GetValidator(ctx, valAddr)
		if err != nil {
			if errors.Is(err, types.ErrNoValidatorFound) {
				continue
			}
			return nil, err
		}
		oldPubKey, err := validator.ConsPubKey()
		if err != nil {
			return nil, err
		}
		var newPubKey cryptotypes.PubKey
		if err := k.cdc.UnmarshalInterface(iterator.Value(), &newPubKey); err != nil {
			return nil, err
		}

		// last is keyed by the encoded operator address and holds Int64Value
		// bytes, not raw address bytes and an int64 as upstream has it.
		valAddrStr, err := k.validatorAddressCodec.BytesToString(valAddr)
		if err != nil {
			return nil, err
		}
		var lastPower int64
		if powerBz, ok := last[valAddrStr]; ok {
			var power gogotypes.Int64Value
			if err := k.cdc.Unmarshal(powerBz, &power); err != nil {
				return nil, err
			}
			lastPower = power.Value
		}
		updates = append(updates, PendingConsKeyRotationUpdate{
			OldPubKey:  oldPubKey,
			NewPubKey:  newPubKey,
			EmitHeight: emitHeight,
			LastPower:  lastPower,
		})
	}
	return updates, nil
}

// ProcessValidatorUpdatesForConsKeyRotations rewrites validator updates that
// reference old consensus keys so the returned batch matches CometBFT's
// key-rotation timeline.
func (k Keeper) ProcessValidatorUpdatesForConsKeyRotations(
	ctx context.Context,
	rotations []PendingConsKeyRotationUpdate,
	updates []abci.ValidatorUpdate,
) ([]abci.ValidatorUpdate, error) {
	if len(rotations) == 0 {
		return updates, nil
	}

	currentHeight := sdk.UnwrapSDKContext(ctx).BlockHeight()
	updateSet, err := newValidatorUpdateSet(updates)
	if err != nil {
		return nil, err
	}

	for _, rotation := range rotations {
		// check if this rotating validator has emitted power updates on its
		// old consensus address. if it has, then we may need to rewrite those
		// to be associated with the cons addr we are rotating to.
		oldAddr := rotation.oldAddr()
		if update, ok := updateSet.Get(oldAddr); ok {
			// depending on what the validator power update on the old cons
			// addr looks like, modify taking into account the pending key
			// rotation.
			rewritten, err := rotatedValidatorUpdates(update, rotation, currentHeight)
			if err != nil {
				return nil, err
			}
			updateSet.Replace(oldAddr, rewritten...)
			continue
		}

		// the rotating validator does not have any power updates being emitted
		// at this height

		// determine if the rotating validator should emit power updates based
		// on its current power and the designated emit height to signal to
		// comet that the validator is changing
		if !rotation.shouldEmitPowerUpdates(currentHeight) {
			continue
		}

		// we should emit power updates for this validator at this height

		// set the key they are rotating away from to 0
		oldUpdate, err := validatorUpdateForPubKey(rotation.OldPubKey, 0)
		if err != nil {
			return nil, err
		}

		// and set the new key they are rotating to to the validators last seen
		// power
		newUpdate, err := validatorUpdateForPubKey(rotation.NewPubKey, rotation.LastPower)
		if err != nil {
			return nil, err
		}
		updateSet.Append([]abci.ValidatorUpdate{oldUpdate, newUpdate}...)
	}

	return updateSet.Updates(), nil
}

// rotatedValidatorUpdates rewrites a normal staking update for a validator
// whose consensus key rotation is still in flight.
func rotatedValidatorUpdates(
	update abci.ValidatorUpdate,
	rotation PendingConsKeyRotationUpdate,
	currentHeight int64,
) ([]abci.ValidatorUpdate, error) {
	switch {
	case update.Power == 0 && rotation.shouldEmitPowerUpdates(currentHeight):
		// A same-block status/power transition removed the validator before the
		// new key should be added. Keep oldkey@0 and avoid emitting newkey@0 for a key
		// Comet has never seen.
		return []abci.ValidatorUpdate{update}, nil
	case update.Power == 0:
		// The rotation was already emitted in an earlier EndBlock, so Comet now
		// tracks the new key even though SDK state still stores the old key.
		newUpdate, err := validatorUpdateForPubKey(rotation.NewPubKey, 0)
		if err != nil {
			return nil, err
		}
		return []abci.ValidatorUpdate{newUpdate}, nil
	case rotation.shouldEmitPowerUpdates(currentHeight):
		// Normal staking emitted old@power at the same height the rotation pair
		// is due. Convert it into the Comet key swap old@0, new@power.
		newUpdate, err := validatorUpdateForPubKey(rotation.NewPubKey, update.Power)
		if err != nil {
			return nil, err
		}
		return []abci.ValidatorUpdate{
			{PubKey: update.PubKey, Power: 0},
			newUpdate,
		}, nil
	default:
		// The key swap was already emitted to Comet, but the SDK-side key swap
		// has not reached applyHeight. Translate old@power to new@power.
		newUpdate, err := validatorUpdateForPubKey(rotation.NewPubKey, update.Power)
		if err != nil {
			return nil, err
		}
		return []abci.ValidatorUpdate{newUpdate}, nil
	}
}

// validatorUpdateForPubKey builds an ABCI validator update for a pubkey.
func validatorUpdateForPubKey(pk cryptotypes.PubKey, power int64) (abci.ValidatorUpdate, error) {
	cmtPubKey, err := cryptocodec.ToCmtProtoPublicKey(pk)
	if err != nil {
		return abci.ValidatorUpdate{}, err
	}
	return abci.ValidatorUpdate{PubKey: cmtPubKey, Power: power}, nil
}

// validatorUpdateSet stores normal validator updates by consensus address while
// preserving their original order and allowing rotation rewrites to replace
// one normal update with zero, one, or multiple updates.
type validatorUpdateSet struct {
	// order preserves the Comet consensus address order of the original
	// validator-state updates.
	order []string

	// replacements stores the update or replacement updates for each original
	// consensus address.
	replacements map[string][]abci.ValidatorUpdate

	// extra stores updates introduced by rotations that had no original
	// validator-state update in this EndBlock.
	extra []abci.ValidatorUpdate
}

// newValidatorUpdateSet creates a new validator update set in order to index
// validator updates by cons addr.
func newValidatorUpdateSet(updates []abci.ValidatorUpdate) (*validatorUpdateSet, error) {
	updateSet := &validatorUpdateSet{
		order:        make([]string, 0, len(updates)),
		replacements: make(map[string][]abci.ValidatorUpdate, len(updates)),
	}
	for _, update := range updates {
		addr, err := validatorUpdateAddress(update)
		if err != nil {
			return nil, err
		}
		if _, ok := updateSet.replacements[addr]; ok {
			return nil, fmt.Errorf("duplicate validator update for consensus address %X", []byte(addr))
		}
		updateSet.order = append(updateSet.order, addr)
		updateSet.replacements[addr] = []abci.ValidatorUpdate{update}
	}
	return updateSet, nil
}

// Get returns the first update currently associated with addr.
func (s *validatorUpdateSet) Get(addr string) (abci.ValidatorUpdate, bool) {
	updates, ok := s.replacements[addr]
	if !ok || len(updates) == 0 {
		return abci.ValidatorUpdate{}, false
	}
	return updates[0], true
}

// Replace replaces the updates associated with addr.
func (s *validatorUpdateSet) Replace(addr string, updates ...abci.ValidatorUpdate) {
	s.replacements[addr] = updates
}

// Append adds updates after all originally ordered updates.
func (s *validatorUpdateSet) Append(updates ...abci.ValidatorUpdate) {
	s.extra = append(s.extra, updates...)
}

// Updates returns the ordered validator updates.
func (s *validatorUpdateSet) Updates() []abci.ValidatorUpdate {
	updates := make([]abci.ValidatorUpdate, 0, len(s.order)+len(s.extra))
	for _, addr := range s.order {
		updates = append(updates, s.replacements[addr]...)
	}
	updates = append(updates, s.extra...)
	return updates
}

// validatorUpdateAddress returns the cons addr for a validator update.
func validatorUpdateAddress(update abci.ValidatorUpdate) (string, error) {
	pk, err := cryptoenc.PubKeyFromProto(update.PubKey)
	if err != nil {
		return "", err
	}
	return string(pk.Address()), nil
}

// PruneMaturedConsKeyRotations retires consensus key rotation state whose
// windows have elapsed at the current block. It removes the maturity-queue
// entry and the per validator re-rotation gate once a rotation leaves the
// unbonding window, and separately retires a rotated-away key's historical
// evidence lock once equivocation evidence for it can no longer be admitted
// (both the time and the block-height window closed).
func (k Keeper) PruneMaturedConsKeyRotations(ctx context.Context) error {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	blockTime := sdkCtx.BlockHeader().Time
	blockHeight := sdkCtx.BlockHeader().Height

	keys, err := k.maturedConsKeyRotationKeys(ctx, blockTime)
	if err != nil {
		return err
	}
	evidenceKeys, err := k.maturedConsKeyEvidenceLockKeys(ctx, blockTime, blockHeight)
	if err != nil {
		return err
	}

	store := k.storeService.OpenKVStore(ctx)
	for _, key := range append(keys, evidenceKeys...) {
		if err := store.Delete(key); err != nil {
			return err
		}
	}
	return nil
}

// maturedConsKeyRotationKeys walks the maturity queue up to blockTime and
// returns the keys to delete to retire the re-rotation rate limit of each
// rotation that has left the unbonding window.
func (k Keeper) maturedConsKeyRotationKeys(ctx context.Context, blockTime time.Time) (keys [][]byte, err error) {
	store := k.storeService.OpenKVStore(ctx)
	iterator, err := store.Iterator(
		types.ConsKeyRotationQueueKey,
		storetypes.PrefixEndBytes(types.GetConsKeyRotationQueueTimePrefix(blockTime)),
	)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, iterator.Close())
	}()

	for ; iterator.Valid(); iterator.Next() {
		maturity, valAddr, err := types.ParseConsKeyRotationQueueKey(iterator.Key())
		if err != nil {
			return nil, err
		}
		keys = append(keys,
			types.GetConsKeyRotationQueueKey(maturity, valAddr),
			types.GetValidatorConsKeyRotationKey(valAddr),
		)
	}
	return keys, nil
}

// maturedConsKeyEvidenceLockKeys walks the evidence-lock retirement queue up to
// blockTime and returns the keys to delete for each rotated-away key whose
// block-height window has also closed at blockHeight.
func (k Keeper) maturedConsKeyEvidenceLockKeys(ctx context.Context, blockTime time.Time, blockHeight int64) (keys [][]byte, err error) {
	store := k.storeService.OpenKVStore(ctx)

	// the queue is keyed by the time window, so iterating up to blockTime yields
	// the entries whose time window has passed
	iterator, err := store.Iterator(
		types.ConsKeyEvidenceExpiryQueueKey,
		storetypes.PrefixEndBytes(types.GetConsKeyEvidenceExpiryQueueTimePrefix(blockTime)),
	)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, iterator.Close())
	}()

	for ; iterator.Valid(); iterator.Next() {
		expiryTime, oldConsAddr, err := types.ParseConsKeyEvidenceExpiryQueueKey(iterator.Key())
		if err != nil {
			return nil, err
		}
		if !blockTime.After(expiryTime) {
			// time window closes strictly after expiryTime; the iterator bound
			// includes the boundary, so skip an exact match.
			continue
		}

		var record types.ConsKeyEvidenceExpiry
		if err := k.cdc.Unmarshal(iterator.Value(), &record); err != nil {
			return nil, err
		}

		// a real expiry height is applyHeight + MaxAgeNumBlocks and so is always
		// positive; a zero height marks the no-evidence-params fallback, where
		// retirement is time-only and the height dimension does not gate.
		if record.ExpiryHeight != 0 && blockHeight <= record.ExpiryHeight {
			// evidence can still be admitted on the height dimension; keep the
			// lock and re-check on a later block.
			continue
		}

		keys = append(keys,
			types.GetConsKeyEvidenceExpiryQueueKey(expiryTime, oldConsAddr),
			types.GetRotationLockedConsAddrIndexKey(oldConsAddr),
		)
	}
	return keys, nil
}

// rotationApplyHeight returns the height that a rotation should be applied at
// given the current context.
func rotationApplyHeight(ctx context.Context) int64 {
	return sdk.UnwrapSDKContext(ctx).BlockHeight() + types.ConsensusUpdateDelay
}

// RotationEvidenceExpiry returns when a rotation should expire from an
// evidence perspective. A rotation is expired once equivocation evidence
// cannot be submitted against the validator on a different key than the key
// they are rotating away from.
//
// Known limitation: the horizon is fixed from the evidence params at rotation
// time and is never revised. A later governance change that lengthens the
// evidence window does not extend already-enqueued rotations, so evidence
// re-admitted by such a change after this lock has expired is not attributable.
func (k Keeper) RotationEvidenceExpiry(ctx context.Context, valAddr sdk.ValAddress) (types.ConsKeyEvidenceExpiry, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	unbondingTime, err := k.UnbondingTime(ctx)
	if err != nil {
		return types.ConsKeyEvidenceExpiry{}, err
	}

	expiryWindow := unbondingTime
	var expiryHeight int64
	if ev := sdkCtx.ConsensusParams().Evidence; ev != nil {
		if ev.MaxAgeDuration > expiryWindow {
			expiryWindow = ev.MaxAgeDuration
		}
		expiryHeight = rotationApplyHeight(ctx) + ev.MaxAgeNumBlocks
	}
	expiryTime := sdkCtx.BlockHeader().Time.Add(expiryWindow)

	return types.ConsKeyEvidenceExpiry{
		ValidatorAddress: valAddr,
		ExpiryTime:       expiryTime,
		ExpiryHeight:     expiryHeight,
	}, nil
}

// RotationMaturityTime returns the time that a rotation will mature at given
// the current context. A rotation matures once the unbonding period has
// elapsed.
func (k Keeper) RotationMaturityTime(ctx context.Context) (time.Time, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	unbondingTime, err := k.UnbondingTime(ctx)
	if err != nil {
		return time.Time{}, err
	}
	return sdkCtx.BlockHeader().Time.Add(unbondingTime), nil
}
