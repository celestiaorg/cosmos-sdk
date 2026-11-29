package baseapp_test

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/stretchr/testify/require"

	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/baseapp"
	baseapptestutil "github.com/cosmos/cosmos-sdk/baseapp/testutil"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

const speedupsBlocks = 24

// speedupsBlockTime is old (catching up) for heights 1-8 and 17-24 and
// current for 9-16, so the block-age rule switches twice.
func speedupsBlockTime(base time.Time, h int64) time.Time {
	if h > 8 && h <= 16 {
		return base
	}
	return base.Add(-time.Hour)
}

type speedupsRun struct {
	ids        []storetypes.CommitID
	blocks     []*abci.ResponseFinalizeBlock
	catchingUp []bool // CatchingUp() and the execution caches, as seen in Commit
	caches     []bool
	logs       string
}

// runSpeedupsChain finalizes speedupsBlocks blocks with mode. host, if set,
// supplies the catch-up signal before each block. A goroutine reads the gate
// meanwhile and, with flip, also flips the host signal at random points, to
// check the gate under -race.
func runSpeedupsChain(t *testing.T, base time.Time, mode string, host func(h int64) bool, flip bool) speedupsRun {
	t.Helper()
	var run speedupsRun
	var suite *BaseAppSuite
	preBlocker := func(ctx sdk.Context, req *abci.RequestFinalizeBlock) (*sdk.ResponsePreBlock, error) {
		for i := 0; i < 8; i++ {
			k := []byte(fmt.Sprintf("k-%d-%d", req.Height, i))
			ctx.KVStore(capKey1).Set(k, bytes.Repeat([]byte{byte(i)}, 32))
			ctx.KVStore(capKey2).Set(k, bytes.Repeat([]byte{byte(req.Height)}, 32))
		}
		ctx.EventManager().EmitEvent(sdk.NewEvent("pre", sdk.NewAttribute("h", fmt.Sprint(req.Height))))
		return &sdk.ResponsePreBlock{}, nil
	}
	precommit := func(sdk.Context) {
		run.catchingUp = append(run.catchingUp, suite.baseApp.CatchingUp())
		run.caches = append(run.caches, sdk.ExecutionCachesEnabled())
	}
	suite = NewBaseAppSuite(t, baseapp.SetSpeedups(mode), func(app *baseapp.BaseApp) {
		app.SetPreBlocker(preBlocker)
		app.SetPrecommiter(precommit)
	})
	app := suite.baseApp
	baseapptestutil.RegisterKeyValueServer(app.MsgServiceRouter(), MsgKeyValueImpl{})
	_, err := app.InitChain(&abci.RequestInitChain{ConsensusParams: &cmtproto.ConsensusParams{}, Time: speedupsBlockTime(base, 1)})
	require.NoError(t, err)

	addr := sdk.AccAddress(secp256k1.GenPrivKeyFromSecret([]byte("speedups")).PubKey().Address())
	txs := func(h int64) [][]byte {
		var out [][]byte
		for i := 0; i < 3; i++ {
			b := suite.txConfig.NewTxBuilder()
			require.NoError(t, b.SetMsgs(&baseapptestutil.MsgKeyValue{
				Key: []byte(fmt.Sprintf("tx-%d-%d", h, i)), Value: bytes.Repeat([]byte("v"), int(h)+i), Signer: addr.String(),
			}))
			setTxSignature(t, b, uint64(i))
			bz, err := suite.txConfig.TxEncoder()(b.GetTx())
			require.NoError(t, err)
			out = append(out, bz)
		}
		return out
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if flip {
				app.SetCatchingUp(i%2 == 0)
			}
			// No store queries: the root module builds against upstream
			// cosmossdk.io/store, whose LastCommitID races with Commit.
			_ = app.CatchingUp()
			_ = sdk.ExecutionCachesEnabled()
		}
	}()

	for h := int64(1); h <= speedupsBlocks; h++ {
		if host != nil {
			app.SetCatchingUp(host(h))
		}
		res, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: h, Time: speedupsBlockTime(base, h), Txs: txs(h)})
		require.NoError(t, err)
		_, err = app.Commit()
		require.NoError(t, err)
		run.blocks = append(run.blocks, res)
		run.ids = append(run.ids, app.LastCommitID())
	}
	close(stop)
	wg.Wait()
	run.logs = suite.logBuffer.String()
	return run
}

// TestSpeedupsGateDeterminism toggles the catch-up gate between blocks and
// checks that commit IDs, events and gas match a run with the speedups off.
func TestSpeedupsGateDeterminism(t *testing.T) {
	sdk.SetExecutionCaches(true)
	base := time.Now().UTC().Truncate(time.Second)
	off := runSpeedupsChain(t, base, baseapp.SpeedupsOff, nil, false)
	for _, r := range off.blocks {
		for _, tx := range r.TxResults {
			require.Equal(t, uint32(0), tx.Code, tx.Log)
			require.NotZero(t, tx.GasUsed)
		}
	}
	require.NotContains(t, off.caches, true, "speedups off never turns the caches on")

	runs := map[string]speedupsRun{
		"always":          runSpeedupsChain(t, base, baseapp.SpeedupsAlways, nil, false),
		"catchup/age":     runSpeedupsChain(t, base, baseapp.SpeedupsCatchUp, nil, false),
		"catchup/host":    runSpeedupsChain(t, base, baseapp.SpeedupsCatchUp, func(h int64) bool { return h%3 != 0 }, false),
		"catchup/racing":  runSpeedupsChain(t, base, baseapp.SpeedupsCatchUp, func(h int64) bool { return h%2 == 0 }, true),
		"off/host":        runSpeedupsChain(t, base, baseapp.SpeedupsOff, func(h int64) bool { return h%2 == 0 }, true),
		"always/host-off": runSpeedupsChain(t, base, baseapp.SpeedupsAlways, func(int64) bool { return false }, false),
	}
	for name, r := range runs {
		require.Equal(t, off.ids, r.ids, "%s: commit IDs differ", name)
		require.Equal(t, off.blocks, r.blocks, "%s: FinalizeBlock responses (events, gas, app hash) differ", name)
	}

	// The gate followed its source, and the caches followed the gate.
	age := runs["catchup/age"]
	for i, c := range age.catchingUp {
		h := int64(i + 1)
		require.Equal(t, h <= 8 || h > 16, c, "height %d", h)
		require.Equal(t, c, age.caches[i], "height %d", h)
	}
	require.Contains(t, age.logs, "catching_up=false height=9 ")
	require.Contains(t, age.logs, "catching_up=true height=17 ")
	host := runs["catchup/host"]
	for i, c := range host.catchingUp {
		require.Equal(t, (i+1)%3 != 0, c, "height %d", i+1)
		require.Equal(t, c, host.caches[i], "height %d", i+1)
	}
	racing := runs["catchup/racing"]
	require.Equal(t, racing.catchingUp, racing.caches, "the caches follow the gate stored at block start")
	require.NotContains(t, runs["always"].caches, false)
	require.NotContains(t, runs["always/host-off"].caches, false)
}

// TestSpeedupsGateFixedUntilCommit checks that the gate is read once at block
// start: a host signal that changes after FinalizeBlock waits for the next block.
func TestSpeedupsGateFixedUntilCommit(t *testing.T) {
	sdk.SetExecutionCaches(true)
	var suite *BaseAppSuite
	var inCommit []bool
	suite = NewBaseAppSuite(t, func(app *baseapp.BaseApp) {
		app.SetPrecommiter(func(sdk.Context) {
			inCommit = append(inCommit, suite.baseApp.CatchingUp(), sdk.ExecutionCachesEnabled())
		})
	})
	app := suite.baseApp
	_, err := app.InitChain(&abci.RequestInitChain{ConsensusParams: &cmtproto.ConsensusParams{}})
	require.NoError(t, err)

	app.SetCatchingUp(true)
	_, err = app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1})
	require.NoError(t, err)
	app.SetCatchingUp(false) // mid-block: ignored until the next block
	require.True(t, app.CatchingUp())
	require.True(t, sdk.ExecutionCachesEnabled())
	_, err = app.Commit()
	require.NoError(t, err)
	require.Equal(t, []bool{true, true}, inCommit)

	_, err = app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 2})
	require.NoError(t, err)
	app.SetCatchingUp(true)
	require.False(t, app.CatchingUp())
	require.False(t, sdk.ExecutionCachesEnabled())
	_, err = app.Commit()
	require.NoError(t, err)
	require.Equal(t, []bool{true, true, false, false}, inCommit)

	logs := suite.logBuffer.String()
	require.Contains(t, logs, "catching_up=true height=1 ")
	require.Contains(t, logs, "catching_up=false height=2 ")
	require.Equal(t, 3, strings.Count(logs, "INF speedups "), "InitChain, then one line per transition")
}

func TestCatchingUpByBlockAge(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, tc := range []struct {
		was  bool
		age  time.Duration
		want bool
	}{
		{false, 11 * time.Minute, true},
		{false, 5 * time.Minute, false}, // not yet entered
		{true, 5 * time.Minute, true},   // not yet left
		{true, 30 * time.Second, false},
		{false, 0, false},
	} {
		require.Equal(t, tc.want, baseapp.CatchingUpByBlockAge(tc.was, now, now.Add(-tc.age)), "was=%v age=%v", tc.was, tc.age)
	}
	require.False(t, baseapp.CatchingUpByBlockAge(true, now, time.Time{}), "a zero block time is never catching up")
}

func TestParseSpeedups(t *testing.T) {
	for in, want := range map[string]string{"": "catchup", " Always ": "always", "off": "off", "CATCHUP": "catchup"} {
		got, err := baseapp.ParseSpeedups(in)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	_, err := baseapp.ParseSpeedups("on")
	require.Error(t, err)
	require.Panics(t, func() { baseapp.SetSpeedups("on")(nil) })
}
