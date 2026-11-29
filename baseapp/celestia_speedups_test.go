package baseapp

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	abci "github.com/tendermint/tendermint/abci/types"
	"github.com/tendermint/tendermint/libs/log"
	tmproto "github.com/tendermint/tendermint/proto/tendermint/types"
	dbm "github.com/tendermint/tm-db"

	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/store/rootmulti"
	storetypes "github.com/cosmos/cosmos-sdk/store/types"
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

// speedupsSeen records the gate and the speedups as DeliverTx and Commit see them.
type speedupsSeen struct {
	app                  *BaseApp
	mu                   sync.Mutex
	deliver, commit      []bool // CatchingUp()
	caches, parallel, on []bool // in Commit
}

func (s *speedupsSeen) ListenBeginBlock(context.Context, abci.RequestBeginBlock, abci.ResponseBeginBlock) error {
	return nil
}

func (s *speedupsSeen) ListenEndBlock(context.Context, abci.RequestEndBlock, abci.ResponseEndBlock) error {
	return nil
}

func (s *speedupsSeen) ListenDeliverTx(context.Context, abci.RequestDeliverTx, abci.ResponseDeliverTx) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliver = append(s.deliver, s.app.CatchingUp())
	return nil
}

func (s *speedupsSeen) ListenCommit(context.Context, abci.ResponseCommit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commit = append(s.commit, s.app.CatchingUp())
	s.caches = append(s.caches, sdk.ExecutionCachesEnabled())
	s.parallel = append(s.parallel, s.app.cms.(*rootmulti.Store).ParallelCommitActive())
	s.on = append(s.on, s.app.speedups.on.Load())
	return nil
}

type speedupsRun struct {
	ids     []storetypes.CommitID
	begin   []abci.ResponseBeginBlock
	deliver [][]abci.ResponseDeliverTx
	end     []abci.ResponseEndBlock
	seen    *speedupsSeen
	logs    string
}

// runSpeedupsChain runs speedupsBlocks blocks with mode. host, if set,
// supplies the catch-up signal before each block. A goroutine queries the
// stores meanwhile and, with flip, also flips the host signal at random
// points, to check the gate under -race.
func runSpeedupsChain(t *testing.T, base time.Time, mode string, host func(h int64) bool, flip bool) speedupsRun {
	t.Helper()
	var logs bytes.Buffer
	var logMu sync.Mutex
	logger := log.NewTMLogger(log.NewSyncWriter(lockedWriter{&logs, &logMu}))
	cdc := codec.NewLegacyAmino()
	registerTestCodec(cdc)
	deliverKey := []byte("deliver-key")
	app := NewBaseApp(t.Name(), logger, dbm.NewMemDB(), testTxDecoder(cdc), SetSpeedups(mode), func(app *BaseApp) {
		app.SetAnteHandler(anteHandlerTxTest(t, capKey1, []byte("ante-key")))
		app.Router().AddRoute(sdk.NewRoute(routeMsgCounter, handlerMsgCounter(t, capKey1, deliverKey)))
		app.SetBeginBlocker(func(ctx sdk.Context, req abci.RequestBeginBlock) abci.ResponseBeginBlock {
			for i := 0; i < 8; i++ {
				k := []byte(fmt.Sprintf("k-%d-%d", req.Header.Height, i))
				ctx.KVStore(capKey1).Set(k, bytes.Repeat([]byte{byte(i)}, 32))
				ctx.KVStore(capKey2).Set(k, bytes.Repeat([]byte{byte(req.Header.Height)}, 32))
			}
			ctx.EventManager().EmitEvent(sdk.NewEvent("pre", sdk.NewAttribute("h", fmt.Sprint(req.Header.Height))))
			return abci.ResponseBeginBlock{Events: ctx.EventManager().ABCIEvents()}
		})
	})
	app.MountStores(capKey1, capKey2)
	app.SetParamStore(&paramStore{db: dbm.NewMemDB()})
	require.NoError(t, app.LoadLatestVersion())
	seen := &speedupsSeen{app: app}
	app.abciListeners = append(app.abciListeners, seen)
	app.InitChain(abci.RequestInitChain{Time: speedupsBlockTime(base, 1)})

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
			_ = app.CatchingUp()
			_ = sdk.ExecutionCachesEnabled()
		}
	}()

	var run speedupsRun
	for h := int64(1); h <= speedupsBlocks; h++ {
		if host != nil {
			app.SetCatchingUp(host(h))
		}
		header := tmproto.Header{Height: h, Time: speedupsBlockTime(base, h)}
		run.begin = append(run.begin, app.BeginBlock(abci.RequestBeginBlock{Header: header}))
		var dtx []abci.ResponseDeliverTx
		for i := int64(0); i < 3; i++ {
			counter := (h-1)*3 + i
			bz, err := cdc.Marshal(newTxCounter(counter, counter))
			require.NoError(t, err)
			res := app.DeliverTx(abci.RequestDeliverTx{Tx: bz})
			require.True(t, res.IsOK(), res.Log)
			dtx = append(dtx, res)
		}
		run.deliver = append(run.deliver, dtx)
		run.end = append(run.end, app.EndBlock(abci.RequestEndBlock{Height: h}))
		app.Commit()
		run.ids = append(run.ids, app.LastCommitID())
	}
	close(stop)
	wg.Wait()
	run.seen = seen
	logMu.Lock()
	run.logs = logs.String()
	logMu.Unlock()
	return run
}

type lockedWriter struct {
	b  *bytes.Buffer
	mu *sync.Mutex
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// TestSpeedupsGateDeterminism toggles the catch-up gate between blocks and
// checks that commit IDs, events and gas match a run with the speedups off.
func TestSpeedupsGateDeterminism(t *testing.T) {
	sdk.SetExecutionCaches(true)
	base := time.Now().UTC().Truncate(time.Second)
	off := runSpeedupsChain(t, base, SpeedupsOff, nil, false)
	require.NotContains(t, off.seen.caches, true, "speedups off never turns the caches on")
	require.NotContains(t, off.seen.parallel, true)

	runs := map[string]speedupsRun{
		"always":          runSpeedupsChain(t, base, SpeedupsAlways, nil, false),
		"catchup/age":     runSpeedupsChain(t, base, SpeedupsCatchUp, nil, false),
		"catchup/host":    runSpeedupsChain(t, base, SpeedupsCatchUp, func(h int64) bool { return h%3 != 0 }, false),
		"catchup/racing":  runSpeedupsChain(t, base, SpeedupsCatchUp, func(h int64) bool { return h%2 == 0 }, true),
		"off/host":        runSpeedupsChain(t, base, SpeedupsOff, func(h int64) bool { return h%2 == 0 }, true),
		"always/host-off": runSpeedupsChain(t, base, SpeedupsAlways, func(int64) bool { return false }, false),
	}
	for name, r := range runs {
		require.Equal(t, off.ids, r.ids, "%s: commit IDs differ", name)
		require.Equal(t, off.begin, r.begin, "%s: BeginBlock differs", name)
		require.Equal(t, off.deliver, r.deliver, "%s: DeliverTx (events, gas) differs", name)
		require.Equal(t, off.end, r.end, "%s: EndBlock differs", name)
		// DeliverTx and Commit saw the value stored at block start.
		for i, c := range r.seen.commit {
			require.Equal(t, []bool{c, c, c}, r.seen.deliver[3*i:3*i+3], "%s: height %d", name, i+1)
			require.Equal(t, r.seen.on[i], r.seen.caches[i], "%s: height %d", name, i+1)
			require.Equal(t, r.seen.on[i], r.seen.parallel[i], "%s: height %d", name, i+1)
		}
	}

	age := runs["catchup/age"]
	for i, c := range age.seen.commit {
		h := int64(i + 1)
		require.Equal(t, h <= 8 || h > 16, c, "height %d", h)
		require.Equal(t, c, age.seen.on[i], "height %d", h)
	}
	require.Regexp(t, regexp.MustCompile(`speedups\s.*height=9 catching_up=false`), age.logs)
	require.Regexp(t, regexp.MustCompile(`speedups\s.*height=17 catching_up=true`), age.logs)
	host := runs["catchup/host"]
	for i, c := range host.seen.commit {
		require.Equal(t, (i+1)%3 != 0, c, "height %d", i+1)
		require.Equal(t, c, host.seen.on[i], "height %d", i+1)
	}
	require.NotContains(t, runs["always"].seen.on, false)
	require.NotContains(t, runs["always/host-off"].seen.on, false)
	require.NotContains(t, runs["off/host"].seen.on, true)
}

// TestSpeedupsGateFixedUntilCommit checks that the gate is read once at block
// start: a host signal that changes mid-block waits for the next block.
func TestSpeedupsGateFixedUntilCommit(t *testing.T) {
	sdk.SetExecutionCaches(true)
	app := setupBaseApp(t)
	app.InitChain(abci.RequestInitChain{})

	app.SetCatchingUp(true)
	app.BeginBlock(abci.RequestBeginBlock{Header: tmproto.Header{Height: 1}})
	app.SetCatchingUp(false) // mid-block: ignored until the next block
	app.EndBlock(abci.RequestEndBlock{Height: 1})
	require.True(t, app.CatchingUp())
	require.True(t, sdk.ExecutionCachesEnabled())
	require.True(t, app.cms.(*rootmulti.Store).ParallelCommitActive())
	app.Commit()

	app.BeginBlock(abci.RequestBeginBlock{Header: tmproto.Header{Height: 2}})
	app.SetCatchingUp(true)
	app.EndBlock(abci.RequestEndBlock{Height: 2})
	require.False(t, app.CatchingUp())
	require.False(t, sdk.ExecutionCachesEnabled())
	require.False(t, app.cms.(*rootmulti.Store).ParallelCommitActive())
	app.Commit()
}

// Signature pre-verification runs only in blocks where the speedups are on.
func TestSignaturePreverifyFollowsGate(t *testing.T) {
	defer secp256k1.EnableSigCache(false)
	decoder := func([]byte) (sdk.Tx, error) { return nil, nil }
	app := NewBaseApp("preverify", log.NewNopLogger(), dbm.NewMemDB(), decoder, SetSignaturePreverify(true))
	require.NoError(t, app.LoadLatestVersion())
	var got int
	app.SetBatchSigPreverifier(func(_ sdk.Context, txs []sdk.Tx) { got = len(txs) })
	for h, catchingUp := range []bool{true, false, true} {
		got = 0
		app.SetCatchingUp(catchingUp)
		app.beginSpeedups(int64(h+1), time.Time{})
		app.setDeliverState(tmproto.Header{Height: int64(h + 1)})
		app.PrepareDeliverTxBatch([][]byte{{1}, {2}, {3}})
		if catchingUp {
			require.Equal(t, 3, got, "height %d", h+1)
		} else {
			require.Zero(t, got, "height %d", h+1)
		}
	}
}

func TestParseSpeedups(t *testing.T) {
	for in, want := range map[string]string{"": "catchup", " Always ": "always", "off": "off", "CATCHUP": "catchup"} {
		got, err := ParseSpeedups(in)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	_, err := ParseSpeedups("on")
	require.Error(t, err)
	require.Panics(t, func() { SetSpeedups("on")(nil) })
	now := time.Unix(1_800_000_000, 0)
	require.True(t, catchingUpByBlockAge(now, now.Add(-11*time.Minute)))
	require.False(t, catchingUpByBlockAge(now, now.Add(-9*time.Minute)))
	require.False(t, catchingUpByBlockAge(now, time.Time{}))
}
