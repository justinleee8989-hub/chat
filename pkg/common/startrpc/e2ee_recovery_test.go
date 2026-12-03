package startrpc

import (
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	chatrpc "github.com/openimsdk/chat/internal/rpc/chat"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/errs"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type recoveryOrderPanic struct{ formatted *atomic.Bool }

func (p recoveryOrderPanic) String() string {
	p.formatted.Store(true)
	return "sensitive-recovery-order-fixture"
}

func (p recoveryOrderPanic) Error() string { return p.String() }

type recoveryOrderServer struct {
	chatpb.UnimplementedChatServer
	mode      string
	formatted atomic.Bool
	called    atomic.Bool
}

func (s *recoveryOrderServer) E2EEKeyGroupState(context.Context, *chatpb.E2EEKeyGroupStateReq) (*chatpb.E2EEKeyGroupStateResp, error) {
	s.called.Store(true)
	switch s.mode {
	case "panic":
		panic(recoveryOrderPanic{&s.formatted})
	case "error":
		return nil, errs.ErrArgs.WrapMsg("sensitive-recovery-order-fixture")
	case "raw-error":
		return nil, recoveryOrderPanic{&s.formatted}
	default:
		return &chatpb.E2EEKeyGroupStateResp{}, nil
	}
}

func TestE2EERecoveryRunsInsideTheActualSharedRPCServerChain(t *testing.T) {
	for _, mode := range []string{"panic", "error", "raw-error", "success"} {
		t.Run(mode, func(t *testing.T) {
			listener := bufconn.Listen(1 << 20)
			server := newRPCServer(grpc.ChainUnaryInterceptor(chatrpc.E2EERecoveryInterceptor))
			handler := &recoveryOrderServer{mode: mode}
			chatpb.RegisterChatServer(server, handler)
			done := make(chan struct{})
			go func() { defer close(done); _ = server.Serve(listener) }()
			t.Cleanup(func() { server.Stop(); _ = listener.Close(); <-done })
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			conn, err := grpc.DialContext(ctx, "passthrough:///e2ee-recovery-fixture",
				grpc.WithTransportCredentials(insecure.NewCredentials()),
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
				grpc.WithBlock())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			ctx = metadata.AppendToOutgoingContext(ctx, constant.OperationID, "e2ee-recovery-order")
			result, err := chatpb.NewChatClient(conn).E2EEKeyGroupState(ctx, &chatpb.E2EEKeyGroupStateReq{DeviceID: "phone", ConversationID: "sg_group1"})
			if !handler.called.Load() {
				t.Fatal("fixture handler was not reached")
			}
			if handler.formatted.Load() {
				t.Fatal("generic RPC recovery formatted the sensitive panic")
			}
			if mode == "success" {
				if err != nil || result == nil {
					t.Fatal("successful RPC changed")
				}
				return
			}
			expected := errs.ErrInternalServer.Code()
			if mode == "error" {
				expected = errs.ErrArgs.Code()
			}
			if err == nil || int(status.Code(err)) != expected {
				t.Fatal("shared RPC error conversion ran in the wrong order")
			}
			if strings.Contains(err.Error(), "sensitive-recovery-order-fixture") {
				t.Fatal("RPC response exposed the panic value")
			}
		})
	}
}
