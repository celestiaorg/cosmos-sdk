package aminojson

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"strconv"
	"testing"

	bankv1beta1 "cosmossdk.io/api/cosmos/bank/v1beta1"
	basev1beta1 "cosmossdk.io/api/cosmos/base/v1beta1"
	txv1beta1 "cosmossdk.io/api/cosmos/tx/v1beta1"
	"cosmossdk.io/x/tx/signing/testutil"
)

func FuzzSignModeGetSignBytes(f *testing.F) {
	if testing.Short() {
		f.Skip("not running in -short mode")
	}

	// 1. Create seeds.
	fee := &txv1beta1.Fee{
		Amount: []*basev1beta1.Coin{{Denom: "uatom", Amount: "1000"}},
	}
	seed := &testutil.HandlerArgumentOptions{
		ChainID: "test-chain",
		Memo:    "sometestmemo",

		Msg: &bankv1beta1.MsgSend{
			FromAddress: "foo",
			ToAddress:   "bar",
			Amount:      []*basev1beta1.Coin{{Denom: "demon", Amount: "100"}},
		},
		AccNum:        1,
		AccSeq:        2,
		SignerAddress: "signerAddress",
		Fee:           fee,
	}

	// A fixed seed keeps the corpus the same on every run.
	rng := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 1e4; i++ {
		blob, err := json.Marshal(seed)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(blob)

		// 1.5. Mutate the seed for the next iteration.
		seed.ChainID = randomString(rng)
		seed.Memo = randomString(rng)
		seed.AccNum = rng.Uint64()
		seed.AccSeq = rng.Uint64()
		seed.Fee = randomFee(rng)
		seed.SignerAddress = randomString(rng)
	}

	ctx := context.Background()
	handler := NewSignModeHandler(SignModeHandlerOptions{})

	// 2. Now run the fuzzers.
	f.Fuzz(func(t *testing.T, in []byte) {
		opts := new(testutil.HandlerArgumentOptions)
		if err := json.Unmarshal(in, opts); err != nil {
			return
		}

		signerData, txData, err := testutil.MakeHandlerArguments(*opts)
		if err != nil {
			return
		}
		_, _ = handler.GetSignBytes(ctx, signerData, txData)
	})
}

// randomString returns a valid UTF-8 string of up to 32 random runes.
func randomString(rng *rand.Rand) string {
	r := make([]rune, rng.IntN(33))
	for i := range r {
		r[i] = rune(rng.IntN(0xD800)) // skip surrogates, which are not valid UTF-8
	}
	return string(r)
}

// randomFee returns a fee with random field values.
func randomFee(rng *rand.Rand) *txv1beta1.Fee {
	fee := &txv1beta1.Fee{
		GasLimit: rng.Uint64(),
		Payer:    randomString(rng),
		Granter:  randomString(rng),
	}
	for i := rng.IntN(4); i > 0; i-- {
		fee.Amount = append(fee.Amount, &basev1beta1.Coin{
			Denom:  randomString(rng),
			Amount: strconv.FormatUint(rng.Uint64(), 10),
		})
	}
	return fee
}
