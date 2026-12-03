package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/errs"
	"google.golang.org/grpc"
)

type sensitiveHTTPError struct{ formatted *bool }

func (e sensitiveHTTPError) Error() string {
	*e.formatted = true
	return "sensitive-upstream-material"
}

type e2eeErrorClient struct {
	chatpb.ChatClient
	called  bool
	failure error
}

func (s *e2eeErrorClient) E2EEKeyGroupState(context.Context, *chatpb.E2EEKeyGroupStateReq, ...grpc.CallOption) (*chatpb.E2EEKeyGroupStateResp, error) {
	s.called = true
	return &chatpb.E2EEKeyGroupStateResp{}, s.failure
}

func TestE2EECallRedactsBindingValidationAndUpstreamFailures(t *testing.T) {
	formatted := false
	for _, tc := range []struct {
		name, body string
		failure    error
		code       int
		called     bool
	}{
		{"binding", `{"deviceID":"phone","conversationID":["sensitive-json-value"]}`, nil, errs.ArgsError, false},
		{"validation", `{"deviceID":"phone","conversationID":"sensitive invalid id"}`, nil, errs.ArgsError, false},
		{"database", `{"deviceID":"phone","conversationID":"sg_group1"}`, sensitiveHTTPError{&formatted}, errs.ServerInternalError, true},
		{"business", `{"deviceID":"phone","conversationID":"sg_group1"}`, eerrs.ErrKeyVersionStale.WrapMsg("sensitive-share"), eerrs.ErrKeyVersionStale.Code(), true},
		{"success", `{"deviceID":"phone","conversationID":"sg_group1"}`, nil, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &e2eeErrorClient{failure: tc.failure}
			api := &Api{chatClient: client}
			router := gin.New()
			router.POST("/e2ee/key/group/state", recoverE2EERequest, limitE2EERequestBody, api.E2EEKeyGroupState)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/e2ee/key/group/state", strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(response, request)
			var result struct {
				ErrCode int    `json:"errCode"`
				ErrMsg  string `json:"errMsg"`
				ErrDlt  string `json:"errDlt"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if client.called != tc.called || result.ErrCode != tc.code || formatted || strings.Contains(response.Body.String(), "sensitive-") {
				t.Fatal("E2EE HTTP boundary leaked material or changed the numeric error contract")
			}
			if tc.code != 0 && (result.ErrMsg != "E2EE request failed" || result.ErrDlt != "") {
				t.Fatal("E2EE failure has noncanonical text or detail")
			}
		})
	}
}
