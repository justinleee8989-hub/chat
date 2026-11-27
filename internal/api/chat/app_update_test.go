package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/protocol/admin"
	"github.com/openimsdk/protocol/constant"
	"google.golang.org/grpc"
)

type pickClient struct {
	admin.AdminClient
	operationID any
}

func (p *pickClient) PickAppUpdate(ctx context.Context, _ *admin.PickAppUpdateReq, _ ...grpc.CallOption) (*admin.PickAppUpdateResp, error) {
	p.operationID = ctx.Value(constant.OperationID)
	return &admin.PickAppUpdateResp{}, nil
}

// expo-updates sends no operationID; the RPC call needs one all the same.
func TestAppUpdateManifestGivesTheRPCAnOperationID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := &pickClient{}
	api := &Api{adminClient: client}
	engine := gin.New()
	engine.GET("/app_update/manifest", api.AppUpdateManifest)
	req := httptest.NewRequest(http.MethodGet, "/app_update/manifest", nil)
	req.Header.Set("expo-protocol-version", "1")
	req.Header.Set("expo-platform", "ios")
	req.Header.Set("expo-runtime-version", "fp1")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || rec.Header().Get("expo-protocol-version") != "1" {
		t.Fatalf("status %d", rec.Code)
	}
	if id, _ := client.operationID.(string); id == "" {
		t.Fatal("the RPC call had no operationID")
	}
}
