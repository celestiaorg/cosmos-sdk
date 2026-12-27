package grpc

import "time"

// SetMaxConnectionIdle sets the idle time after which the gRPC server closes a
// connection, and returns a function that restores the previous value.
func SetMaxConnectionIdle(d time.Duration) (restore func()) {
	old := maxConnectionIdle
	maxConnectionIdle = d
	return func() { maxConnectionIdle = old }
}
