package multisig_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	cmtmldsa65 "github.com/cometbft/cometbft/crypto/mldsa65"

	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/codec/legacy"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptocodec "github.com/cosmos/cosmos-sdk/crypto/codec"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
)

// hybridKeys returns a 2-of-2 multisig of a secp256k1 key and an ML-DSA-65 key.
func hybridKeys(t *testing.T) (*secp256k1.PrivKey, *mldsa65.PrivKey, *kmultisig.LegacyAminoPubKey) {
	t.Helper()
	ecdsa := secp256k1.GenPrivKey()
	pq, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	pk := kmultisig.NewLegacyAminoPubKey(2, []cryptotypes.PubKey{ecdsa.PubKey(), pq.PubKey()})
	return ecdsa, &pq, pk
}

func TestHybridMultisigVerify(t *testing.T) {
	msg := []byte("hybrid account sign bytes")
	getSignBytes := func(signing.SignMode) ([]byte, error) { return msg, nil }

	ecdsa, pq, pk := hybridKeys(t)
	pubKeys := pk.GetPubKeys()
	require.Len(t, pk.Address(), 20)

	ecdsaSig, err := ecdsa.Sign(msg)
	require.NoError(t, err)
	pqSig, err := pq.Sign(msg)
	require.NoError(t, err)
	mode := signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON

	// Both members sign: valid.
	sig := multisig.NewMultisig(2)
	require.NoError(t, multisig.AddSignatureFromPubKey(sig, &signing.SingleSignatureData{SignMode: mode, Signature: ecdsaSig}, pubKeys[0], pubKeys))
	require.NoError(t, multisig.AddSignatureFromPubKey(sig, &signing.SingleSignatureData{SignMode: mode, Signature: pqSig}, pubKeys[1], pubKeys))
	require.NoError(t, pk.VerifyMultisignature(getSignBytes, sig))

	// Only the ECDSA member signs: below threshold.
	sig = multisig.NewMultisig(2)
	require.NoError(t, multisig.AddSignatureFromPubKey(sig, &signing.SingleSignatureData{SignMode: mode, Signature: ecdsaSig}, pubKeys[0], pubKeys))
	require.Error(t, pk.VerifyMultisignature(getSignBytes, sig))

	// Only the ML-DSA member signs: below threshold.
	sig = multisig.NewMultisig(2)
	require.NoError(t, multisig.AddSignatureFromPubKey(sig, &signing.SingleSignatureData{SignMode: mode, Signature: pqSig}, pubKeys[1], pubKeys))
	require.Error(t, pk.VerifyMultisignature(getSignBytes, sig))

	// A bad ML-DSA signature fails.
	badPQSig := append([]byte(nil), pqSig...)
	badPQSig[0] ^= 0xff
	sig = multisig.NewMultisig(2)
	require.NoError(t, multisig.AddSignatureFromPubKey(sig, &signing.SingleSignatureData{SignMode: mode, Signature: ecdsaSig}, pubKeys[0], pubKeys))
	require.NoError(t, multisig.AddSignatureFromPubKey(sig, &signing.SingleSignatureData{SignMode: mode, Signature: badPQSig}, pubKeys[1], pubKeys))
	require.Error(t, pk.VerifyMultisignature(getSignBytes, sig))
}

func TestHybridMultisigEncoding(t *testing.T) {
	_, _, pk := hybridKeys(t)

	// Amino (used for the multisig address and legacy sign mode).
	bz, err := legacy.Cdc.Marshal(pk)
	require.NoError(t, err)
	var aminoPk cryptotypes.PubKey
	require.NoError(t, legacy.Cdc.Unmarshal(bz, &aminoPk))
	require.Equal(t, pk.Threshold, aminoPk.(*kmultisig.LegacyAminoPubKey).Threshold)

	// Amino JSON (used by the keyring and legacy sign mode).
	jsonBz, err := legacy.Cdc.MarshalJSON(pk)
	require.NoError(t, err)
	require.Contains(t, string(jsonBz), cmtmldsa65.PubKeyName)
	var jsonPk cryptotypes.PubKey
	require.NoError(t, legacy.Cdc.UnmarshalJSON(jsonBz, &jsonPk))
	require.True(t, pk.Equals(jsonPk))
	require.Equal(t, pk.Address(), jsonPk.Address())

	// Proto Any (used in tx signer infos and on-chain accounts).
	registry := codectypes.NewInterfaceRegistry()
	cryptocodec.RegisterInterfaces(registry)
	cdc := codec.NewProtoCodec(registry)
	bz, err = cdc.MarshalInterface(pk)
	require.NoError(t, err)
	var protoPk cryptotypes.PubKey
	require.NoError(t, cdc.UnmarshalInterface(bz, &protoPk))
	require.True(t, pk.Equals(protoPk))
	require.Equal(t, pk.Address(), protoPk.Address())
}
