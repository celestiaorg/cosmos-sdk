// Package mldsa65 implements ML-DSA-65 (FIPS 204) keys for SDK accounts.
//
// Keys and signatures use the FIPS 204 packed encoding. The proto messages and
// amino names match upstream cosmos-sdk v0.55, so wallets interoperate.
package mldsa65

import (
	"bytes"
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
	"github.com/cometbft/cometbft/crypto"
	"github.com/cometbft/cometbft/crypto/tmhash"

	"github.com/cosmos/cosmos-sdk/codec"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
)

const (
	// PrivKeySize is the size in bytes of a packed ML-DSA-65 private key.
	PrivKeySize = mldsa65.PrivateKeySize
	// PubKeySize is the size in bytes of a packed ML-DSA-65 public key.
	PubKeySize = mldsa65.PublicKeySize
	// SignatureSize is the size in bytes of an ML-DSA-65 signature.
	SignatureSize = mldsa65.SignatureSize
	// SeedSize is the size in bytes of the seed that derives a key pair.
	SeedSize = mldsa65.SeedSize

	// KeyType is the algorithm name of ML-DSA-65 keys.
	KeyType = "ml_dsa_65"
	// PrivKeyName is the amino route of the private key (same as upstream).
	PrivKeyName = "cometbft/PrivKeyMlDsa65"
	// PubKeyName is the amino route of the public key (same as upstream).
	PubKeyName = "cometbft/PubKeyMlDsa65"
)

var (
	errInvalidPrivKey = errors.New("invalid mldsa65 private key")
	errInvalidPubKey  = errors.New("invalid mldsa65 public key")
)

// ===============================================================================================
// Private Key
// ===============================================================================================

var (
	_ cryptotypes.PrivKey  = &PrivKey{}
	_ codec.AminoMarshaler = &PrivKey{}
)

// NewPrivateKeyFromBytes validates and wraps packed private key bytes.
func NewPrivateKeyFromBytes(bz []byte) (PrivKey, error) {
	if _, err := parsePrivKey(bz); err != nil {
		return PrivKey{}, err
	}
	return PrivKey{Key: bytes.Clone(bz)}, nil
}

// GenPrivKey generates a new private key from OS randomness.
func GenPrivKey() (PrivKey, error) {
	_, sk, err := mldsa65.GenerateKey(crypto.CReader())
	if err != nil {
		return PrivKey{}, err
	}
	return privKeyFromCircl(sk)
}

// GenPrivKeyFromSeed derives a private key from a 32-byte seed. The same seed
// always gives the same key.
func GenPrivKeyFromSeed(seed []byte) (PrivKey, error) {
	if len(seed) != SeedSize {
		return PrivKey{}, fmt.Errorf("mldsa65: seed must be %d bytes, got %d", SeedSize, len(seed))
	}
	var s [SeedSize]byte
	copy(s[:], seed)
	_, sk := mldsa65.NewKeyFromSeed(&s)
	return privKeyFromCircl(sk)
}

func privKeyFromCircl(sk *mldsa65.PrivateKey) (PrivKey, error) {
	bz, err := sk.MarshalBinary()
	if err != nil {
		return PrivKey{}, err
	}
	return PrivKey{Key: bz}, nil
}

func parsePrivKey(bz []byte) (*mldsa65.PrivateKey, error) {
	if len(bz) != PrivKeySize {
		return nil, errInvalidPrivKey
	}
	sk := new(mldsa65.PrivateKey)
	if err := sk.UnmarshalBinary(bz); err != nil {
		return nil, errInvalidPrivKey
	}
	return sk, nil
}

// Bytes returns the packed private key bytes.
func (privKey PrivKey) Bytes() []byte {
	return privKey.Key
}

// PubKey returns the public key, or nil if the private key bytes are invalid.
func (privKey PrivKey) PubKey() cryptotypes.PubKey {
	sk, err := parsePrivKey(privKey.Key)
	if err != nil {
		return nil
	}
	pk, ok := sk.Public().(*mldsa65.PublicKey)
	if !ok {
		return nil
	}
	bz, err := pk.MarshalBinary()
	if err != nil {
		return nil
	}
	return &PubKey{Key: bz}
}

// Equals reports whether other is an ML-DSA-65 key with the same bytes. It
// compares the bytes in constant time.
func (privKey PrivKey) Equals(other cryptotypes.LedgerPrivKey) bool {
	return privKey.Type() == other.Type() && subtle.ConstantTimeCompare(privKey.Bytes(), other.Bytes()) == 1
}

// Type returns the algorithm name.
func (PrivKey) Type() string {
	return KeyType
}

// Sign returns a deterministic ML-DSA-65 signature of msg with an empty context.
func (privKey PrivKey) Sign(msg []byte) ([]byte, error) {
	sk, err := parsePrivKey(privKey.Key)
	if err != nil {
		return nil, err
	}
	sig := make([]byte, SignatureSize)
	if err := mldsa65.SignTo(sk, msg, nil, false, sig); err != nil {
		return nil, err
	}
	return sig, nil
}

// MarshalAmino overrides Amino binary marshaling.
func (privKey PrivKey) MarshalAmino() ([]byte, error) {
	return privKey.Key, nil
}

// UnmarshalAmino overrides Amino binary marshaling.
func (privKey *PrivKey) UnmarshalAmino(bz []byte) error {
	if len(bz) != PrivKeySize {
		return errInvalidPrivKey
	}
	privKey.Key = bz
	return nil
}

// MarshalAminoJSON overrides Amino JSON marshaling.
func (privKey PrivKey) MarshalAminoJSON() ([]byte, error) {
	return privKey.MarshalAmino()
}

// UnmarshalAminoJSON overrides Amino JSON marshaling.
func (privKey *PrivKey) UnmarshalAminoJSON(bz []byte) error {
	return privKey.UnmarshalAmino(bz)
}

// ===============================================================================================
// Public Key
// ===============================================================================================

var (
	_ cryptotypes.PubKey   = &PubKey{}
	_ codec.AminoMarshaler = &PubKey{}
)

// Address returns SHA256(pubkey) truncated to 20 bytes, as for ed25519 keys.
// It panics if the key has the wrong length, like the other SDK key types.
func (pubKey PubKey) Address() crypto.Address {
	if len(pubKey.Key) != PubKeySize {
		panic(fmt.Sprintf("length of pubkey is incorrect, got: %d expected: %d", len(pubKey.Key), PubKeySize))
	}
	return crypto.Address(tmhash.SumTruncated(pubKey.Key))
}

// VerifySignature reports whether sig is a valid signature of msg.
func (pubKey PubKey) VerifySignature(msg, sig []byte) bool {
	if len(sig) != SignatureSize || len(pubKey.Key) != PubKeySize {
		return false
	}
	pk := new(mldsa65.PublicKey)
	if err := pk.UnmarshalBinary(pubKey.Key); err != nil {
		return false
	}
	return mldsa65.Verify(pk, msg, nil, sig)
}

// Bytes returns the packed public key bytes.
func (pubKey PubKey) Bytes() []byte {
	return pubKey.Key
}

// Type returns the algorithm name.
func (PubKey) Type() string {
	return KeyType
}

// Equals reports whether other is an ML-DSA-65 key with the same bytes.
func (pubKey PubKey) Equals(other cryptotypes.PubKey) bool {
	return pubKey.Type() == other.Type() && bytes.Equal(pubKey.Bytes(), other.Bytes())
}

// String returns the hex form of the public key.
func (pubKey PubKey) String() string {
	return fmt.Sprintf("PubKeyMlDsa65{%X}", pubKey.Key)
}

// MarshalAmino overrides Amino binary marshaling.
func (pubKey PubKey) MarshalAmino() ([]byte, error) {
	return pubKey.Key, nil
}

// UnmarshalAmino overrides Amino binary marshaling.
func (pubKey *PubKey) UnmarshalAmino(bz []byte) error {
	if len(bz) != PubKeySize {
		return errInvalidPubKey
	}
	pubKey.Key = bz
	return nil
}

// MarshalAminoJSON overrides Amino JSON marshaling.
func (pubKey PubKey) MarshalAminoJSON() ([]byte, error) {
	return pubKey.MarshalAmino()
}

// UnmarshalAminoJSON overrides Amino JSON marshaling.
func (pubKey *PubKey) UnmarshalAminoJSON(bz []byte) error {
	return pubKey.UnmarshalAmino(bz)
}
