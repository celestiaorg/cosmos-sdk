package types

import "sync/atomic"

// executionCachesOff is false by default, so the execution caches are on.
var executionCachesOff atomic.Bool

// executionCachesIdle pauses the caches between blocks; see SetExecutionCachesActive.
var executionCachesIdle atomic.Bool

// ExecutionCachesEnabled reports whether the execution caches are set and
// active. They memoize decodes after the store read, so gas and results never change.
func ExecutionCachesEnabled() bool { return !executionCachesOff.Load() && !executionCachesIdle.Load() }

// SetExecutionCachesActive turns the caches on or off for the next block
// without changing the execution-caches setting. Call it only between blocks.
func SetExecutionCachesActive(active bool) { executionCachesIdle.Store(!active) }

// SetExecutionCaches turns the execution caches on or off for the process.
// Nodes set it at startup from app.toml [performance] execution-caches.
func SetExecutionCaches(enabled bool) { executionCachesOff.Store(!enabled) }
