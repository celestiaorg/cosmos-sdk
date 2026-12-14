package types_test

import (
	"fmt"
	"math/rand"
	"runtime"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// The ref* functions are the per-coin Add implementations that the DecCoins
// helpers must stay identical to.

func refTruncateDecimal(coins sdk.DecCoins) (truncatedCoins sdk.Coins, changeCoins sdk.DecCoins) {
	for _, coin := range coins {
		truncated, change := coin.TruncateDecimal()
		if !truncated.IsZero() {
			truncatedCoins = truncatedCoins.Add(truncated)
		}
		if !change.IsZero() {
			changeCoins = changeCoins.Add(change)
		}
	}
	return truncatedCoins, changeCoins
}

func refMap(coins sdk.DecCoins, f func(math.LegacyDec) math.LegacyDec) sdk.DecCoins {
	var res sdk.DecCoins
	for _, coin := range coins {
		out := sdk.DecCoin{Denom: coin.Denom, Amount: f(coin.Amount)}
		if !out.IsZero() {
			res = res.Add(out)
		}
	}
	return res
}

func refMulDec(coins sdk.DecCoins, d math.LegacyDec) sdk.DecCoins {
	return refMap(coins, func(a math.LegacyDec) math.LegacyDec { return a.Mul(d) })
}

func refMulDecTruncate(coins sdk.DecCoins, d math.LegacyDec) sdk.DecCoins {
	if d.IsZero() {
		return sdk.DecCoins{}
	}
	return refMap(coins, func(a math.LegacyDec) math.LegacyDec { return a.MulTruncate(d) })
}

func refQuoDec(coins sdk.DecCoins, d math.LegacyDec) sdk.DecCoins {
	if d.IsZero() {
		panic("invalid zero decimal")
	}
	return refMap(coins, func(a math.LegacyDec) math.LegacyDec { return a.Quo(d) })
}

func refQuoDecTruncate(coins sdk.DecCoins, d math.LegacyDec) sdk.DecCoins {
	if d.IsZero() {
		panic("invalid zero decimal")
	}
	return refMap(coins, func(a math.LegacyDec) math.LegacyDec { return a.QuoTruncate(d) })
}

// describe renders coins so that nil, empty, order and exact amounts all show.
func describe[T fmt.Stringer](coins []T) string {
	if coins == nil {
		return "nil"
	}
	out := fmt.Sprintf("len=%d:", len(coins))
	for _, c := range coins {
		out += c.String() + ";"
	}
	return out
}

// outcome runs f and returns its rendered result or its panic value.
func outcome(f func() string) (res string) {
	defer func() {
		if r := recover(); r != nil {
			res = fmt.Sprintf("panic: %v", r)
		}
	}()
	return f()
}

func cloneDecCoins(coins sdk.DecCoins) sdk.DecCoins {
	if coins == nil {
		return nil
	}
	out := make(sdk.DecCoins, len(coins))
	for i, c := range coins {
		out[i] = c
		if !c.Amount.IsNil() {
			out[i].Amount = c.Amount.Clone()
		}
	}
	return out
}

// requireSameAsRef checks every changed helper against its reference for one input.
func requireSameAsRef(t *testing.T, coins sdk.DecCoins, d math.LegacyDec) {
	t.Helper()
	orig := cloneDecCoins(coins)
	scale := func(f func(sdk.DecCoins, math.LegacyDec) sdk.DecCoins) string {
		return outcome(func() string { return describe(f(coins, d)) })
	}
	truncate := func(f func(sdk.DecCoins) (sdk.Coins, sdk.DecCoins)) string {
		return outcome(func() string {
			truncated, change := f(coins)
			return describe(truncated) + " | " + describe(change)
		})
	}
	msg := fmt.Sprintf("coins=%s d=%s", describe(coins), d)

	require.Equal(t, truncate(refTruncateDecimal), truncate(sdk.DecCoins.TruncateDecimal), "TruncateDecimal %s", msg)
	require.Equal(t, scale(refMulDec), scale(sdk.DecCoins.MulDec), "MulDec %s", msg)
	require.Equal(t, scale(refMulDecTruncate), scale(sdk.DecCoins.MulDecTruncate), "MulDecTruncate %s", msg)
	require.Equal(t, scale(refQuoDec), scale(sdk.DecCoins.QuoDec), "QuoDec %s", msg)
	require.Equal(t, scale(refQuoDecTruncate), scale(sdk.DecCoins.QuoDecTruncate), "QuoDecTruncate %s", msg)
	require.Equal(t, describe(orig), describe(coins), "input was modified")
}

func randDec(r *rand.Rand) math.LegacyDec {
	var d math.LegacyDec
	switch r.Intn(8) {
	case 0:
		return math.LegacyZeroDec()
	case 1: // whole number: no change
		d = math.LegacyNewDec(r.Int63n(1000) + 1)
	case 2: // below one: truncates to zero
		d = math.LegacyNewDecWithPrec(r.Int63n(999)+1, 3)
	case 3: // smallest unit: products and quotients can round to zero
		d = math.LegacySmallestDec()
	case 4:
		d = math.LegacyNewDecWithPrec(r.Int63(), 18)
	default:
		d = math.LegacyNewDecWithPrec(r.Int63n(1_000_000_000), int64(r.Intn(10)))
	}
	if r.Intn(10) == 0 {
		d = d.Neg()
	}
	return d
}

// randDecCoins returns a random set. Valid sets are sorted with unique denoms;
// the other shapes may be unsorted or hold duplicate, zero or negative coins.
func randDecCoins(r *rand.Rand) sdk.DecCoins {
	if r.Intn(40) == 0 {
		return nil
	}
	n := r.Intn(12)
	coins := make(sdk.DecCoins, 0, n)
	shape := r.Intn(4)
	for i := 0; i < n; i++ {
		denom := fmt.Sprintf("denom%02d", r.Intn(30))
		if shape == 0 {
			denom = fmt.Sprintf("denom%02d", i)
		}
		coins = append(coins, sdk.DecCoin{Denom: denom, Amount: randDec(r)})
	}
	switch shape {
	case 1: // sorted, duplicates possible
		sort.SliceStable(coins, func(i, j int) bool { return coins[i].Denom < coins[j].Denom })
	case 2: // sorted and unique, from the random pool
		sort.SliceStable(coins, func(i, j int) bool { return coins[i].Denom < coins[j].Denom })
		uniq := coins[:0]
		for i, c := range coins {
			if i == 0 || c.Denom != coins[i-1].Denom {
				uniq = append(uniq, c)
			}
		}
		coins = uniq
	}
	return coins
}

func TestDecCoinsHelpersMatchReference(t *testing.T) {
	r := rand.New(rand.NewSource(4117))
	for i := 0; i < 20_000; i++ {
		requireSameAsRef(t, randDecCoins(r), randDec(r))
	}
}

func TestDecCoinsHelpersMatchReferenceEdgeCases(t *testing.T) {
	dec := math.LegacyMustNewDecFromStr
	c := func(denom, amount string) sdk.DecCoin { return sdk.DecCoin{Denom: denom, Amount: dec(amount)} }
	huge := math.LegacyNewDecFromInt(math.NewIntWithDecimal(1, 70))

	sets := map[string]sdk.DecCoins{
		"nil":               nil,
		"empty":             {},
		"single":            {c("a", "1.5")},
		"single zero":       {c("a", "0")},
		"all zero":          {c("a", "0"), c("b", "0")},
		"whole numbers":     {c("a", "1"), c("b", "2")},
		"fractions only":    {c("a", "0.1"), c("b", "0.2")},
		"mixed":             {c("a", "0.5"), c("b", "3"), c("c", "0"), c("d", "7.25")},
		"unsorted":          {c("b", "1.5"), c("a", "2.5")},
		"duplicate":         {c("a", "1.5"), c("a", "2.5")},
		"duplicate cancels": {c("a", "1.5"), c("a", "-1.5")},
		"negative":          {c("a", "1.5"), c("b", "-2.5")},
		"negative first":    {c("a", "-0.5"), c("b", "2.5")},
		"empty denom":       {c("", "1.5")},
		"invalid denom":     {c("a", "1.5"), c("b!", "2.5")},
		"uppercase denom":   {c("A", "1.5"), c("a", "2.5")},
		"nil amount":        {c("a", "1.5"), {Denom: "b"}},
		"overflow":          {{Denom: "a", Amount: huge}, c("b", "1")},
		"unsorted invalid":  {c("b", "-1"), c("a", "1.5"), c("", "2")},
	}
	decs := []math.LegacyDec{
		dec("0"), dec("1"), dec("-1"), dec("0.5"), dec("3"), dec("0.000000000000000001"), huge, {},
	}
	for name, coins := range sets {
		for _, d := range decs {
			t.Run(fmt.Sprintf("%s/%s", name, d), func(t *testing.T) {
				requireSameAsRef(t, coins, d)
			})
		}
	}
}

func FuzzDecCoinsHelpersMatchReference(f *testing.F) {
	for _, seed := range []int64{0, 1, 4117} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed int64) {
		r := rand.New(rand.NewSource(seed))
		requireSameAsRef(t, randDecCoins(r), randDec(r))
	})
}

// allocatedBytes returns the heap bytes that one call of f allocates.
func allocatedBytes(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestDecCoinsHelpersScaleLinearly checks that four times the denoms costs
// about four times the memory. Allocated bytes are used because they do not
// depend on machine speed.
func TestDecCoinsHelpersScaleLinearly(t *testing.T) {
	const small, factor = 2_000, 4
	makeCoins := func(n int) sdk.DecCoins {
		coins := make(sdk.DecCoins, n)
		for i := range coins {
			coins[i] = sdk.NewDecCoinFromDec(fmt.Sprintf("denom%06d", i), math.LegacyNewDecWithPrec(25, 1))
		}
		return coins
	}
	d := math.LegacyNewDecWithPrec(15, 1)
	helpers := map[string]func(sdk.DecCoins){
		"TruncateDecimal": func(c sdk.DecCoins) { c.TruncateDecimal() },
		"MulDec":          func(c sdk.DecCoins) { c.MulDec(d) },
		"MulDecTruncate":  func(c sdk.DecCoins) { c.MulDecTruncate(d) },
		"QuoDec":          func(c sdk.DecCoins) { c.QuoDec(d) },
		"QuoDecTruncate":  func(c sdk.DecCoins) { c.QuoDecTruncate(d) },
	}
	smallCoins, largeCoins := makeCoins(small), makeCoins(small*factor)
	for name, helper := range helpers {
		t.Run(name, func(t *testing.T) {
			smallBytes := allocatedBytes(func() { helper(smallCoins) })
			largeBytes := allocatedBytes(func() { helper(largeCoins) })
			// Linear cost gives a ratio near 4, quadratic cost near 16.
			require.Less(t, largeBytes, 2*factor*smallBytes,
				"%d denoms allocate %d bytes, %d denoms allocate %d bytes", small, smallBytes, small*factor, largeBytes)
		})
	}
}
