package types

import (
	"encoding/binary"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	// ChangePubKeySignBytesPrefix separates the MsgChangePubKey proof of
	// possession from every other message a key signs.
	ChangePubKeySignBytesPrefix = "cosmos-sdk/MsgChangePubKey"

	// EventTypeChangePubKey is emitted when an account changes its public key.
	EventTypeChangePubKey = "change_pub_key"
	// AttributeKeyAddress is the address of the account that changed its key.
	AttributeKeyAddress = "address"
)

var (
	_ sdk.Msg                            = &MsgChangePubKey{}
	_ codectypes.UnpackInterfacesMessage = &MsgChangePubKey{}
)

// NewMsgChangePubKey returns a MsgChangePubKey that sets the public key of the
// account at address to pubKey. sig is the signature by pubKey over
// ChangePubKeySignBytes.
func NewMsgChangePubKey(address string, pubKey cryptotypes.PubKey, sig []byte) (*MsgChangePubKey, error) {
	pkAny, err := codectypes.NewAnyWithValue(pubKey)
	if err != nil {
		return nil, err
	}
	return &MsgChangePubKey{Address: address, PubKey: pkAny, PubKeySignature: sig}, nil
}

// UnpackInterfaces implements UnpackInterfacesMessage.
func (msg *MsgChangePubKey) UnpackInterfaces(unpacker codectypes.AnyUnpacker) error {
	var pk cryptotypes.PubKey
	return unpacker.UnpackAny(msg.PubKey, &pk)
}

// ChangePubKeySignBytes returns the bytes the new key signs to prove
// possession in a MsgChangePubKey. They bind the chain, the account and the
// key, so a proof cannot be replayed for another chain, account or key type.
func ChangePubKeySignBytes(chainID string, accountNumber uint64, address []byte, pubKey cryptotypes.PubKey) []byte {
	typeURL := sdk.MsgTypeURL(pubKey)
	key := pubKey.Bytes()
	bz := make([]byte, 0, len(ChangePubKeySignBytesPrefix)+len(chainID)+len(address)+len(typeURL)+len(key)+5*binary.MaxVarintLen64)
	bz = append(bz, ChangePubKeySignBytesPrefix...)
	bz = appendLengthPrefixed(bz, []byte(chainID))
	bz = binary.BigEndian.AppendUint64(bz, accountNumber)
	bz = appendLengthPrefixed(bz, address)
	bz = appendLengthPrefixed(bz, []byte(typeURL))
	return appendLengthPrefixed(bz, key)
}

func appendLengthPrefixed(bz, field []byte) []byte {
	bz = binary.AppendUvarint(bz, uint64(len(field)))
	return append(bz, field...)
}
