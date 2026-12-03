package chat

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
)

func TestE2EEBodyCapsRemainScopedToTheMatchedRoute(t *testing.T) {
	for _, tc := range []struct {
		path  string
		limit int
	}{
		{"/e2ee/report/submit", 3 << 20},
		{"/e2ee/key/group/put", chatpb.E2EEMaxRequestBody},
	} {
		for _, extra := range []int{0, 1} {
			reached := false
			router := gin.New()
			router.POST(tc.path, limitE2EERequestBody, func(c *gin.Context) {
				reached = true
				body, err := io.ReadAll(c.Request.Body)
				if err != nil || len(body) != tc.limit {
					t.Fatal("body not preserved")
				}
				c.Status(http.StatusNoContent)
			})
			request := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(bytes.Repeat([]byte{' '}, tc.limit+extra)))
			request.ContentLength = -1
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if reached != (extra == 0) {
				t.Fatalf("incorrect request cap for %s", tc.path)
			}
			if extra != 0 {
				var result struct {
					ErrCode int `json:"errCode"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.ErrCode == 0 {
					t.Fatal("oversized request did not return the standard error envelope")
				}
			}
		}
	}
}
