package chat

import (
	"context"

	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"google.golang.org/grpc"
)

// EmailInterceptor puts the emails a request carries in lower case before its
// handler runs (chatpb.NormalizeEmails), so no handler has to remember to.
func EmailInterceptor(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	chatpb.NormalizeEmails(req)
	return handler(ctx, req)
}
