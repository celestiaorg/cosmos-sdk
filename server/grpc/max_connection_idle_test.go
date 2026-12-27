package grpc_test

import (
	"context"
	"net"
	"testing"
	"time"

	gogogrpc "github.com/cosmos/gogoproto/grpc"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"

	"cosmossdk.io/log"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/server/config"
	servergrpc "github.com/cosmos/cosmos-sdk/server/grpc"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
)

// noServiceApp is an application that registers no gRPC service.
type noServiceApp struct {
	servertypes.Application
}

func (noServiceApp) RegisterGRPCServer(gogogrpc.Server) {}

// TestGRPCServerClosesIdleConnections checks that the server closes a
// connection that stays idle, so that an idle client cannot hold a slot of
// MaxOpenConnections forever.
func TestGRPCServerClosesIdleConnections(t *testing.T) {
	const idle = time.Second
	t.Cleanup(servergrpc.SetMaxConnectionIdle(idle))

	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := reserved.Addr().String()
	require.NoError(t, reserved.Close())

	encCfg := moduletestutil.MakeTestEncodingConfig()
	clientCtx := client.Context{}.WithInterfaceRegistry(encCfg.InterfaceRegistry).WithTxConfig(encCfg.TxConfig)
	cfg := config.GRPCConfig{Address: address, MaxOpenConnections: 1}
	srv, err := servergrpc.NewGRPCServer(clientCtx, noServiceApp{}, cfg)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- servergrpc.StartGRPCServer(ctx, log.NewNopLogger(), cfg, srv)
	}()
	t.Cleanup(func() {
		srv.Stop()
		cancel()
		<-done
	})

	// An idle client takes the only slot and sends no request.
	idleClient, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = idleClient.Close() })
	idleClient.Connect()
	require.Eventually(t, func() bool {
		return idleClient.GetState() == connectivity.Ready
	}, 10*time.Second, 10*time.Millisecond)

	waiting, err := net.Dial("tcp", address)
	require.NoError(t, err)
	t.Cleanup(func() { _ = waiting.Close() })
	_, err = waiting.Write([]byte("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n\x00\x00\x00\x04\x00\x00\x00\x00\x00"))
	require.NoError(t, err)

	// The server does not serve the waiting connection while the slot is taken.
	require.NoError(t, waiting.SetReadDeadline(time.Now().Add(idle/4)))
	_, err = waiting.Read(make([]byte, 1))
	require.Error(t, err)

	// The server closes the idle connection, and then serves the waiting one.
	require.NoError(t, waiting.SetReadDeadline(time.Now().Add(5*idle)))
	_, err = waiting.Read(make([]byte, 1))
	require.NoError(t, err, "the idle connection still holds the only slot")
}
