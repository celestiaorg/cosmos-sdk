package v1_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	v1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
)

// The error for a deposit period that is not positive must not hold a pointer
// address: x/gov can store this text in a proposal's failed reason.
func TestParamsValidateBasicMaxDepositPeriodError(t *testing.T) {
	for _, period := range []time.Duration{0, -time.Second} {
		first, second := v1.DefaultParams(), v1.DefaultParams()
		a, b := period, period
		first.MaxDepositPeriod, second.MaxDepositPeriod = &a, &b

		err := first.ValidateBasic()
		require.EqualError(t, err, "maximum deposit period must be positive: "+period.String())
		require.EqualError(t, second.ValidateBasic(), err.Error())
	}
}
