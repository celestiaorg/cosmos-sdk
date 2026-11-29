package baseapp

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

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

// Block-age thresholds; the same as the deferred-persistence "sync" rule.
const (
	catchUpEnterLag = 10 * time.Minute
	catchUpLeaveLag = time.Minute
)

// CatchingUpByBlockAge reports whether a node is catching up: it starts when
// a block is over 10 minutes old and stops once a block is under a minute old.
func CatchingUpByBlockAge(wasCatchingUp bool, now, blockTime time.Time) bool {
	if blockTime.IsZero() {
		return false
	}
	lag := catchUpEnterLag
	if wasCatchingUp {
		lag = catchUpLeaveLag
	}
	return now.Sub(blockTime) > lag
}

// catchUpGate decides once per block, at its start, whether the node is
// catching up, and turns the speedups (parallel commit, execution caches) on
// or off for that block. The speedups never change results, so the gate only
// picks between byte-identical paths.
type catchUpGate struct {
	mode string
	now  func() time.Time // wall clock: picks the path only

	hostSet atomic.Bool // a host supplies the signal; block age is not used
	host    atomic.Bool // latest host signal, read at block start

	catchingUp atomic.Bool // stored at block start, read through Commit
	started    bool        // a block has started
}

// SetSpeedups sets when the speedups run: "catchup" (default), "always" or
// "off". The parallel-commit and execution-caches settings still turn each
// speedup off.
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
		now = CatchingUpByBlockAge(was, clock(), blockTime)
	}
	g.catchingUp.Store(now)

	mode := g.mode
	if mode == "" {
		mode = SpeedupsCatchUp
	}
	on := mode == SpeedupsAlways || (mode == SpeedupsCatchUp && now)
	if rms, ok := app.cms.(interface{ SetParallelCommitActive(bool) }); ok {
		rms.SetParallelCommitActive(on)
	}
	sdk.SetExecutionCachesActive(on)

	if !g.started || was != now {
		app.logger.Info("speedups", "height", height, "catching_up", now, "mode", mode, "on", on, "host_signal", g.hostSet.Load())
	}
	g.started = true
}
