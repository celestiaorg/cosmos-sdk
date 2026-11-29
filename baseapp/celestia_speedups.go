package baseapp

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cosmos/cosmos-sdk/store/rootmulti"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Speedups modes (app.toml [performance] speedups).
const (
	// SpeedupsCatchUp runs the speedups only while the node is catching up.
	SpeedupsCatchUp = "catchup"
	// SpeedupsAlways runs the speedups at all times.
	SpeedupsAlways = "always"
	// SpeedupsOff never runs the speedups.
	SpeedupsOff = "off"
)

// ParseSpeedups returns the speedups mode for s; empty means "catchup".
func ParseSpeedups(s string) (string, error) {
	switch m := strings.ToLower(strings.TrimSpace(s)); m {
	case "":
		return SpeedupsCatchUp, nil
	case SpeedupsCatchUp, SpeedupsAlways, SpeedupsOff:
		return m, nil
	default:
		return "", fmt.Errorf("invalid speedups %q: want %q, %q or %q", s, SpeedupsCatchUp, SpeedupsAlways, SpeedupsOff)
	}
}

// catchingUpByBlockAge applies the deferred-persistence "sync" rule: a block
// over rootmulti.CatchUpThreshold (10 minutes) old is replayed while catching up.
func catchingUpByBlockAge(now, blockTime time.Time) bool {
	return !blockTime.IsZero() && now.Sub(blockTime) > rootmulti.CatchUpThreshold
}

// catchUpGate decides once per block, at its start, whether the node is
// catching up, and turns the speedups (parallel commit, execution caches,
// signature pre-verification) on or off for that block. The speedups never change results, so the gate only
// picks between byte-identical paths.
type catchUpGate struct {
	mode string
	now  func() time.Time // wall clock: picks the path only

	hostSet atomic.Bool // a host supplies the signal; block age is not used
	host    atomic.Bool // latest host signal, read at block start

	catchingUp atomic.Bool // stored at block start, read through Commit
	on         atomic.Bool // the speedups run in this block
	started    bool        // a block has started
}

// SetSpeedups sets when the speedups run: "catchup" (default), "always" or
// "off". The parallel-commit, execution-caches and signature-preverify
// settings still turn each speedup off.
func SetSpeedups(mode string) func(*BaseApp) {
	return func(app *BaseApp) {
		m, err := ParseSpeedups(mode)
		if err != nil {
			panic(err)
		}
		app.speedups.mode = m
	}
}

// SetCatchingUp supplies whether the node is catching up, e.g. from CometBFT
// block sync. Once called, it replaces the block-age rule. It takes effect at
// the start of the next block.
func (app *BaseApp) SetCatchingUp(catchingUp bool) {
	app.speedups.host.Store(catchingUp)
	app.speedups.hostSet.Store(true)
}

// CatchingUp reports whether the current block runs as catching up.
func (app *BaseApp) CatchingUp() bool {
	return app.speedups.catchingUp.Load()
}

// beginSpeedups stores the catch-up state for the block starting at height
// and turns the speedups on or off for it. Call it only at block start.
func (app *BaseApp) beginSpeedups(height int64, blockTime time.Time) {
	g := app.speedups
	was := g.catchingUp.Load()
	var now bool
	if g.hostSet.Load() {
		now = g.host.Load()
	} else {
		clock := g.now
		if clock == nil {
			clock = time.Now
		}
		now = catchingUpByBlockAge(clock(), blockTime)
	}
	g.catchingUp.Store(now)

	mode := g.mode
	if mode == "" {
		mode = SpeedupsCatchUp
	}
	on := mode == SpeedupsAlways || (mode == SpeedupsCatchUp && now)
	g.on.Store(on)
	if rms, ok := app.cms.(interface{ SetParallelCommitActive(bool) }); ok {
		rms.SetParallelCommitActive(on)
	}
	sdk.SetExecutionCachesActive(on)

	if !g.started || was != now {
		app.logger.Info("speedups", "height", height, "catching_up", now, "mode", mode, "on", on, "host_signal", g.hostSet.Load())
	}
	g.started = true
}
