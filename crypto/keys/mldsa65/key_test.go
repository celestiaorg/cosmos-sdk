package mldsa65_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptocodec "github.com/cosmos/cosmos-sdk/crypto/codec"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
)

func TestSizes(t *testing.T) {
	// FIPS 204 ML-DSA-65 sizes.
	require.Equal(t, 1952, mldsa65.PubKeySize)
	require.Equal(t, 4032, mldsa65.PrivKeySize)
	require.Equal(t, 3309, mldsa65.SignatureSize)
	require.Equal(t, 32, mldsa65.SeedSize)
}

func TestSignAndVerify(t *testing.T) {
	priv, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	require.Len(t, priv.Bytes(), mldsa65.PrivKeySize)

	pub := priv.PubKey()
	require.NotNil(t, pub)
	require.Equal(t, mldsa65.KeyType, pub.Type())
	require.Len(t, pub.Bytes(), mldsa65.PubKeySize)
	require.Len(t, pub.Address(), 20)

	msg := []byte("hello mldsa65")
	sig, err := priv.Sign(msg)
	require.NoError(t, err)
	require.Len(t, sig, mldsa65.SignatureSize)
	require.True(t, pub.VerifySignature(msg, sig))

	tampered := append([]byte(nil), msg...)
	tampered[0] ^= 0xff
	require.False(t, pub.VerifySignature(tampered, sig))

	require.False(t, pub.VerifySignature(msg, sig[:len(sig)-1]))
	require.False(t, pub.VerifySignature(msg, nil))

	other, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	require.False(t, other.PubKey().VerifySignature(msg, sig))
}

func TestVerifySignatureRejectsMalformedPubKey(t *testing.T) {
	priv, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	msg := []byte("msg")
	sig, err := priv.Sign(msg)
	require.NoError(t, err)

	for _, key := range [][]byte{nil, {}, make([]byte, mldsa65.PubKeySize-1), make([]byte, mldsa65.PubKeySize+1)} {
		pub := mldsa65.PubKey{Key: key}
		require.False(t, pub.VerifySignature(msg, sig))
	}
}

func TestRoundTripFromBytes(t *testing.T) {
	priv, err := mldsa65.GenPrivKey()
	require.NoError(t, err)

	got, err := mldsa65.NewPrivateKeyFromBytes(priv.Bytes())
	require.NoError(t, err)
	require.True(t, priv.Equals(&got))
	require.True(t, priv.PubKey().Equals(got.PubKey()))

	_, err = mldsa65.NewPrivateKeyFromBytes(priv.Bytes()[1:])
	require.Error(t, err)
}

func TestGenPrivKeyFromSeedDeterministic(t *testing.T) {
	seed := make([]byte, mldsa65.SeedSize)
	for i := range seed {
		seed[i] = byte(i)
	}

	a, err := mldsa65.GenPrivKeyFromSeed(seed)
	require.NoError(t, err)
	b, err := mldsa65.GenPrivKeyFromSeed(seed)
	require.NoError(t, err)
	require.Equal(t, a.Bytes(), b.Bytes())
	require.True(t, a.PubKey().Equals(b.PubKey()))

	seed[0] ^= 0xff
	c, err := mldsa65.GenPrivKeyFromSeed(seed)
	require.NoError(t, err)
	require.NotEqual(t, a.Bytes(), c.Bytes())
}

func TestGenPrivKeyFromSeedWrongSize(t *testing.T) {
	_, err := mldsa65.GenPrivKeyFromSeed(make([]byte, mldsa65.SeedSize-1))
	require.Error(t, err)
}

func TestAddressPanicsOnWrongSize(t *testing.T) {
	pub := mldsa65.PubKey{Key: make([]byte, mldsa65.PubKeySize-1)}
	require.Panics(t, func() { pub.Address() })
}

// TestProtoAnyTypeURL pins the upstream (cosmos-sdk v0.55) type URL so that
// wallets built for upstream interoperate.
func TestProtoAnyTypeURL(t *testing.T) {
	registry := codectypes.NewInterfaceRegistry()
	cryptocodec.RegisterInterfaces(registry)
	cdc := codec.NewProtoCodec(registry)

	priv, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	pub := priv.PubKey()

	anyPub, err := codectypes.NewAnyWithValue(pub)
	require.NoError(t, err)
	require.Equal(t, "/cosmos.crypto.mldsa65.PubKey", anyPub.TypeUrl)

	bz, err := cdc.MarshalInterfaceJSON(pub)
	require.NoError(t, err)
	var got cryptotypes.PubKey
	require.NoError(t, cdc.UnmarshalInterfaceJSON(bz, &got))
	require.True(t, pub.Equals(got))

	var gotPriv cryptotypes.PrivKey
	bz, err = cdc.MarshalInterface(&priv)
	require.NoError(t, err)
	require.NoError(t, cdc.UnmarshalInterface(bz, &gotPriv))
	require.True(t, priv.Equals(gotPriv))
}

func TestAminoRoundTrip(t *testing.T) {
	cdc := codec.NewLegacyAmino()
	cryptocodec.RegisterCrypto(cdc)

	priv, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	pub := priv.PubKey()

	bz, err := cdc.MarshalJSON(pub)
	require.NoError(t, err)
	require.Contains(t, string(bz), mldsa65.PubKeyName)

	var got cryptotypes.PubKey
	require.NoError(t, cdc.UnmarshalJSON(bz, &got))
	require.True(t, pub.Equals(got))

	var badPub mldsa65.PubKey
	require.Error(t, badPub.UnmarshalAmino(make([]byte, mldsa65.PubKeySize-1)))
	var badPriv mldsa65.PrivKey
	require.Error(t, badPriv.UnmarshalAmino(make([]byte, mldsa65.PrivKeySize-1)))
}
