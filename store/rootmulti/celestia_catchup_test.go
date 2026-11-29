package rootmulti

import (
	"testing"

	dbm "github.com/cosmos/cosmos-db"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/log"
	"cosmossdk.io/store/metrics"
)

func TestParallelCommitActive(t *testing.T) {
	rs := NewStore(dbm.NewMemDB(), log.NewNopLogger(), metrics.NewNoOpMetrics())
	require.True(t, rs.useParallel())
	rs.SetParallelCommitActive(false)
	require.False(t, rs.useParallel())
	rs.SetParallelCommitActive(true)
	require.True(t, rs.useParallel())
	rs.SetParallelCommit(false)
	require.False(t, rs.useParallel(), "the setting still turns it off")
}
