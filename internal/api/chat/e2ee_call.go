package chat

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/a2r"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/checker"
	"google.golang.org/grpc"
)

// Reuse the existing binder, validator and response format, while preventing
// parse errors and upstream details from becoming E2EE HTTP response contents.
func e2eeCall[A, B, C any](c *gin.Context, rpc func(C, context.Context, *A, ...grpc.CallOption) (*B, error), client C) {
	e2eeCallThen(c, rpc, client, nil)
}

// e2eeCallThen also runs then after the RPC succeeds, before answering. It is
// work on the side: the RPC's result is the answer either way.
func e2eeCallThen[A, B, C any](c *gin.Context, rpc func(C, context.Context, *A, ...grpc.CallOption) (*B, error), client C, then func(context.Context, *A)) {
	req, err := a2r.ParseRequestNotCheck[A](c)
	if err != nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(err))
		return
	}
	if err = checker.Validate(req); err != nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(err))
		return
	}
	resp, err := rpc(client, c, req)
	if err == nil && then != nil {
		then(c, req)
	}
	if err != nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(err))
		return
	}
	apiresp.GinSuccess(c, e2eeJSONResponse(resp))
}
