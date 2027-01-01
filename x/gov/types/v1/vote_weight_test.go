package v1_test

import (
	"math/big"
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"cosmossdk.io/math"

	v1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
)

// isValidWeight is the reference: a full parse of the weight, in (0, 1].
func isValidWeight(weight string) bool {
	dec, err := math.LegacyNewDecFromStr(weight)
	return err == nil && dec.IsPositive() && dec.LTE(math.LegacyOneDec())
}

func requireSameValidity(t *testing.T, weight string) {
	t.Helper()
	option := v1.WeightedVoteOption{Option: v1.OptionYes, Weight: weight}
	want := isValidWeight(weight)
	require.Equal(t, want, option.IsValid(), "IsValid(%q)", weight)
	require.Equal(t, want, v1.ValidWeightedVoteOption(option), "ValidWeightedVoteOption(%q)", weight)
}

// TestWeightValidityMatchesFullParse checks that the length check rejects only
// weights that the full parse rejects too.
func TestWeightValidityMatchesFullParse(t *testing.T) {
	zeros := strings.Repeat("0", 1000)
	for _, weight := range []string{
		"", "0", "1", "1.", ".5", "+.5", "0.5", "-0.5", "-1", "+1", "+0.5", "++1", "+-1", "1.0", "2", "10", "abc",
		"1.000000000000000000", "1.0000000000000000000", "1.000000000000000001", "0.000000000000000001", "0.999999999999999999",
		zeros + "1", zeros + "1.000000000000000000", "+" + zeros + "1.000000000000000000", zeros + "0.5", zeros + "2",
		"-" + zeros + "1", zeros, zeros + ".1", "0." + zeros, "1" + zeros, "1." + zeros, strings.Repeat("9", 1000), "0.1.1", "0_1", " 1", "1e0", "0x1",
		"--1", "--.5", "--1.000000000000000000", "--1.000000000000000001", "--" + zeros + "1.000000000000000000", "--" + zeros + "2",
	} {
		requireSameValidity(t, weight)
	}

	const alphabet = "000000111259.+-_x"
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 200_000; i++ {
		b := make([]byte, r.Intn(40))
		for j := range b {
			b[j] = alphabet[r.Intn(len(alphabet))]
		}
		requireSameValidity(t, string(b))
	}
	// Well-formed weights near the bounds, behind every prefix of up to three signs.
	signs := []string{""}
	for i := 0; i < len(signs); i++ {
		if len(signs[i]) < 3 {
			signs = append(signs, signs[i]+"+", signs[i]+"-")
		}
	}
	for i := 0; i < 50_000; i++ {
		frac := new(big.Int).Rand(r, big.NewInt(1_000_000_000_000_000_000)).String()
		frac = strings.Repeat("0", r.Intn(20-min(len(frac), 19))) + frac
		requireSameValidity(t, signs[i%len(signs)]+strings.Repeat("0", r.Intn(30))+string("012"[r.Intn(3)])+"."+frac)
	}
}

// TestTooLongWeightIsNotParsed checks that the length check comes before the
// parse, which allocates.
func TestTooLongWeightIsNotParsed(t *testing.T) {
	option := v1.WeightedVoteOption{Option: v1.OptionYes, Weight: "1.0000000000000000000"}
	require.Zero(t, testing.AllocsPerRun(10, func() { option.IsValid() }))
	require.Zero(t, testing.AllocsPerRun(10, func() { v1.ValidWeightedVoteOption(option) }))
}
