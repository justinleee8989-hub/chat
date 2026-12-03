package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/mw"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type sensitiveRPCPanic struct{ formatted *bool }

func (p sensitiveRPCPanic) String() string {
	*p.formatted = true
	return "sensitive-rpc-panic-fixture"
}

func TestE2EERecoverySanitizesBeforeTheSharedRPCBoundary(t *testing.T) {
	formatted := false
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(constant.OperationID, "e2ee-recovery-fixture"))
	req := &chatpb.E2EEKeyGroupStateReq{DeviceID: "phone", ConversationID: "sg_group1"}
	info := &grpc.UnaryServerInfo{FullMethod: "/" + chatpb.Chat_ServiceDesc.ServiceName + "/E2EEKeyGroupState"}
	resp, err := mw.RpcServerInterceptor(ctx, req, info, func(ctx context.Context, req any) (any, error) {
		return E2EERecoveryInterceptor(ctx, req, info, func(context.Context, any) (any, error) {
			panic(sensitiveRPCPanic{&formatted})
		})
	})
	if resp != nil || err == nil || int(status.Code(err)) != errs.ErrInternalServer.Code() || formatted || strings.Contains(err.Error(), "sensitive-") {
		t.Fatal("panic was not sanitized before the shared RPC error converter")
	}
}

func TestE2EERecoveryPreservesSuccessAndRedactsReturnedErrors(t *testing.T) {
	info := &grpc.UnaryServerInfo{FullMethod: "/" + chatpb.Chat_ServiceDesc.ServiceName + "/E2EEKeyGroupState"}
	expected := &chatpb.E2EEKeyGroupStateResp{}
	result, err := E2EERecoveryInterceptor(context.Background(), nil, info, func(context.Context, any) (any, error) { return expected, nil })
	if result != expected || err != nil {
		t.Fatal("successful handler result changed")
	}
	for _, handlerErr := range []error{errors.New("sensitive-handler-error"), errs.ErrArgs.WrapMsg("sensitive-handler-detail")} {
		result, err = E2EERecoveryInterceptor(context.Background(), nil, info, func(context.Context, any) (any, error) { return expected, handlerErr })
		var coded errs.CodeError
		if result != nil || !errors.As(err, &coded) || coded.Msg() != "E2EE request failed" || coded.Detail() != "" {
			t.Fatal("ordinary handler error escaped redaction")
		}
		code := errs.ServerInternalError
		if errors.Is(handlerErr, errs.ErrArgs) {
			code = errs.ArgsError
		}
		if coded.Code() != code {
			t.Fatal("business error code changed")
		}
	}
}

func TestE2EERecoveryLeavesOtherMethodsToTheirExistingBoundary(t *testing.T) {
	for _, method := range []string{"/" + chatpb.Chat_ServiceDesc.ServiceName + "/Login", "/another.service/E2EEKeyGroupState"} {
		func() {
			defer func() {
				if recover() != "ordinary-panic-fixture" {
					t.Fatal("unrelated panic was intercepted")
				}
			}()
			_, _ = E2EERecoveryInterceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: method}, func(context.Context, any) (any, error) { panic("ordinary-panic-fixture") })
			t.Fatal("unrelated panic was swallowed")
		}()
	}
}
