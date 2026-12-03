package chat

import (
	"context"
	"strings"

	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/errs"
	"google.golang.org/grpc"
)

// E2EERecoveryInterceptor must run inside the shared RPC logging interceptor so
// that handler errors and panics are redacted before the outer logger sees them.
func E2EERecoveryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
	if !strings.HasPrefix(info.FullMethod, "/"+chatpb.Chat_ServiceDesc.ServiceName+"/E2EE") {
		return handler(ctx, req)
	}
	defer func() {
		if recover() != nil {
			resp = nil
			err = errs.ErrInternalServer.WrapMsg("E2EE request failed")
		}
	}()
	resp, err = handler(imapi.WithRedactedLogs(ctx), req)
	if err != nil {
		return nil, eerrs.RedactE2EEError(err)
	}
	return resp, nil
}
