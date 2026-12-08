package keeper

import (
	"context"
	"fmt"

	errorsmod "cosmossdk.io/errors"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

var _ types.MsgServer = msgServer{}

type msgServer struct {
	ak AccountKeeper
}

// NewMsgServerImpl returns an implementation of the x/auth MsgServer interface.
func NewMsgServerImpl(ak AccountKeeper) types.MsgServer {
	return &msgServer{
		ak: ak,
	}
}

func (ms msgServer) UpdateParams(goCtx context.Context, msg *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	if ms.ak.authority != msg.Authority {
		return nil, fmt.Errorf(
			"expected gov account as only signer for proposal message; invalid authority; expected %s, got %s",
			ms.ak.authority, msg.Authority)
	}

	if err := msg.Params.Validate(); err != nil {
		return nil, err
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := ms.ak.Params.Set(ctx, msg.Params); err != nil {
		return nil, err
	}

	return &types.MsgUpdateParamsResponse{}, nil
}

// ChangePubKey sets a new public key on the signing account. The address does
// not change, and from then on the account's transactions must be signed by
// the new key. The new key must sign a proof of possession, so an account
// cannot be locked by a mistyped key or bound to a key its owner does not hold.
func (ms msgServer) ChangePubKey(goCtx context.Context, msg *types.MsgChangePubKey) (*types.MsgChangePubKeyResponse, error) {
	addr, err := ms.ak.AddressCodec().StringToBytes(msg.Address)
	if err != nil {
		return nil, errorsmod.Wrapf(sdkerrors.ErrInvalidAddress, "invalid address: %s", err)
	}
	if msg.PubKey == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidPubKey, "public key is required")
	}
	pubKey, ok := msg.PubKey.GetCachedValue().(cryptotypes.PubKey)
	if !ok {
		return nil, errorsmod.Wrapf(sdkerrors.ErrInvalidPubKey, "cannot unpack %s as a public key", msg.PubKey.TypeUrl)
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	params := ms.ak.GetParams(ctx)
	var verifyCost uint64
	switch pk := pubKey.(type) {
	case *secp256k1.PubKey:
		if len(pk.Key) != secp256k1.PubKeySize {
			return nil, errorsmod.Wrapf(sdkerrors.ErrInvalidPubKey, "secp256k1 public key must be %d bytes", secp256k1.PubKeySize)
		}
		verifyCost = params.SigVerifyCostSecp256k1
	case *ed25519.PubKey:
		if len(pk.Key) != ed25519.PubKeySize {
			return nil, errorsmod.Wrapf(sdkerrors.ErrInvalidPubKey, "ed25519 public key must be %d bytes", ed25519.PubKeySize)
		}
		verifyCost = params.SigVerifyCostED25519
	default:
		return nil, errorsmod.Wrapf(sdkerrors.ErrInvalidPubKey, "unsupported public key type %T", pubKey)
	}

	acc := ms.ak.GetAccount(ctx, addr)
	if acc == nil {
		return nil, errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "account %s does not exist", msg.Address)
	}
	if _, ok := acc.(sdk.ModuleAccountI); ok {
		return nil, errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "module account %s cannot change its public key", msg.Address)
	}
	if current := acc.GetPubKey(); current != nil && current.Equals(pubKey) {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidPubKey, "new public key equals the current one")
	}

	ctx.GasMeter().ConsumeGas(verifyCost, "change pubkey: verify proof of possession")
	signBytes := types.ChangePubKeySignBytes(ctx.ChainID(), acc.GetAccountNumber(), addr, pubKey)
	if !pubKey.VerifySignature(signBytes, msg.PubKeySignature) {
		return nil, errorsmod.Wrap(sdkerrors.ErrUnauthorized, "invalid proof of possession for the new public key")
	}

	if err := acc.SetPubKey(pubKey); err != nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidPubKey, err.Error())
	}
	ms.ak.SetAccount(ctx, acc)

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeChangePubKey,
		sdk.NewAttribute(types.AttributeKeyAddress, msg.Address),
	))
	return &types.MsgChangePubKeyResponse{}, nil
}
