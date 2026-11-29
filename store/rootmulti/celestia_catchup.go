package rootmulti

// SetParallelCommitActive turns parallel commit on or off for the next block
// without changing the parallel-commit setting. Call it only between blocks.
func (rs *Store) SetParallelCommitActive(active bool) {
	rs.parallelIdle.Store(!active)
}

// useParallel reports whether parallel commit is set and active.
func (rs *Store) useParallel() bool {
	return rs.parallelCommit && !rs.parallelIdle.Load()
}
