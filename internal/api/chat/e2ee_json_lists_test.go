package chat

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type directoryJSONServer struct{ chatpb.UnimplementedChatServer }

func (*directoryJSONServer) E2EEDeviceFind(_ context.Context, req *chatpb.E2EEDeviceFindReq) (*chatpb.E2EEDeviceFindResp, error) {
	response := &chatpb.E2EEDeviceFindResp{Users: []*chatpb.E2EEPublicDirectoryEntry{}}
	if req.UserIDs[0] == "alice" {
		response.Users = append(response.Users, &chatpb.E2EEPublicDirectoryEntry{
			UserID: "alice", AmkVersion: 1, AmkPub: []byte{1, 2, 3},
			Devices: []*chatpb.E2EEPublicDevice{}, Revocations: []*chatpb.E2EEPublicRevocation{},
		})
	}
	return response, nil
}

func TestE2EEHTTPEmptyListsSurviveGRPC(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	chatpb.RegisterChatServer(server, &directoryJSONServer{})
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close(); <-done })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	connection, err := grpc.DialContext(ctx, "passthrough:///directory-json-fixture",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }), grpc.WithBlock())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	client := chatpb.NewChatClient(connection)
	missing, err := client.E2EEDeviceFind(ctx, &chatpb.E2EEDeviceFindReq{UserIDs: []string{"missing"}})
	if err != nil || missing.Users != nil {
		t.Fatal("fixture must reproduce an empty list becoming nil across gRPC")
	}
	api := &Api{chatClient: client}
	router := gin.New()
	router.POST("/e2ee/device/find", api.E2EEDeviceFind)
	for _, user := range []string{"missing", "alice"} {
		t.Run(user, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/e2ee/device/find", strings.NewReader(`{"userIDs":["`+user+`"]}`))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(response, request)
			var result struct {
				ErrCode int            `json:"errCode"`
				Data    map[string]any `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			users, array := result.Data["users"].([]any)
			if response.Code != http.StatusOK || result.ErrCode != 0 || !array {
				t.Fatalf("directory must be a JSON array after gRPC: %s", response.Body.String())
			}
			if user == "missing" {
				if len(users) != 0 {
					t.Fatal("unknown account must produce an explicitly empty directory")
				}
				return
			}
			if len(users) != 1 {
				t.Fatal("expected one existing account")
			}
			entry := users[0].(map[string]any)
			for _, name := range []string{"devices", "revocations"} {
				values, ok := entry[name].([]any)
				if !ok || len(values) != 0 {
					t.Fatalf("nested %s must remain an empty JSON array", name)
				}
			}
			if entry["amkPub"] != "AQID" || entry["amkVersion"] != float64(1) {
				t.Fatal("list normalization changed base64 bytes or numeric int64 fields")
			}
		})
	}
}
