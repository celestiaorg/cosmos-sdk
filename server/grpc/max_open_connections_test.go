package grpc_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"cosmossdk.io/log"

	"github.com/cosmos/cosmos-sdk/server/config"
	servergrpc "github.com/cosmos/cosmos-sdk/server/grpc"
)

// TestStartGRPCServerLimitsConnections checks that the server serves at most
// MaxOpenConnections connections, and that a waiting connection is served when
// another one closes.
func TestStartGRPCServerLimitsConnections(t *testing.T) {
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := reserved.Addr().String()
	require.NoError(t, reserved.Close())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	srv := grpc.NewServer()
	go func() {
		done <- servergrpc.StartGRPCServer(ctx, log.NewNopLogger(), config.GRPCConfig{Address: address, MaxOpenConnections: 2}, srv)
	}()
	t.Cleanup(func() {
		srv.Stop()
		cancel()
		<-done
	})

	dial := func() net.Conn {
		var conn net.Conn
		require.Eventually(t, func() bool {
			var err error
			conn, err = net.Dial("tcp", address)
			return err == nil
		}, 10*time.Second, 10*time.Millisecond)
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	// served reports whether the server greets conn with its HTTP/2 settings.
	served := func(conn net.Conn, wait time.Duration) bool {
		_, err := conn.Write([]byte("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n\x00\x00\x00\x04\x00\x00\x00\x00\x00"))
		require.NoError(t, err)
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(wait)))
		_, err = conn.Read(make([]byte, 1))
		return err == nil
	}

	first, second := dial(), dial()
	require.True(t, served(first, 10*time.Second))
	require.True(t, served(second, 10*time.Second))

	third := dial()
	require.False(t, served(third, 300*time.Millisecond))

	require.NoError(t, first.Close())
	require.NoError(t, third.SetReadDeadline(time.Now().Add(10*time.Second)))
	_, err = third.Read(make([]byte, 1))
	require.NoError(t, err)
}
