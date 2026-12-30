package v1

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The legacy check has the same rule as Params.ValidateBasic: no pointer
// address in the error text.
func TestValidateDepositParamsMaxDepositPeriodError(t *testing.T) {
	period := time.Duration(0)
	err := validateDepositParams(DepositParams{MaxDepositPeriod: &period})
	require.EqualError(t, err, "maximum deposit period must be positive: 0s")

	err = validateDepositParams(DepositParams{})
	require.EqualError(t, err, "maximum deposit period must be positive: <nil>")
}
