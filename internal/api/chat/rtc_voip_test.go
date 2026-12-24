package chat

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	chatconstant "github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/common/rtcauthority"
	"github.com/openimsdk/protocol/constant"
)

// voipTokenRequest posts body to RTCVoIPToken as qa-user; it returns the response and what the IM
// server was asked (nil for nothing).
func voipTokenRequest(t *testing.T, body string) (string, *imVoIPTokenReq) {
	t.Helper()
	var sent *imVoIPTokenReq
	imServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/third/voip_token" || r.Header.Get(constant.Token) != "test-admin-token" {
			t.Errorf("IM request %s with token %q", r.URL.Path, r.Header.Get(constant.Token))
		}
		data, _ := io.ReadAll(r.Body)
		sent = &imVoIPTokenReq{}
		if err := json.Unmarshal(data, sent); err != nil {
			t.Errorf("IM request %s: %v", data, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errCode":0}`))
	}))
	defer imServer.Close()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.ContextWithFallback = true
	api := &Api{rtcAuthority: &rtcauthority.Service{}, imURL: imServer.URL, imApiCaller: testMessageExtrasCaller{}}
	r.POST("/user/rtc/voip_token", func(c *gin.Context) {
		c.Request = c.Request.WithContext(mctx.WithOpUserID(c.Request.Context(), "qa-user", chatconstant.NormalUser))
		api.RTCVoIPToken(c)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/user/rtc/voip_token", strings.NewReader(body)))
	return w.Body.String(), sent
}

func TestVoIPTokenGoesToTheIMServerForTheSignedInUser(t *testing.T) {
	token := strings.Repeat("ab", 32)
	resp, sent := voipTokenRequest(t, `{"token":"`+token+`"}`)
	if !strings.Contains(resp, `"errCode":0`) {
		t.Fatalf("response %s", resp)
	}
	if want := (imVoIPTokenReq{UserID: "qa-user", Token: token, ExpireTime: voipTokenLifetime}); sent == nil || *sent != want {
		t.Fatalf("IM request %+v", sent)
	}
	// Empty turns VoIP pushes off: the IM server removes it.
	resp, sent = voipTokenRequest(t, `{"token":""}`)
	if !strings.Contains(resp, `"errCode":0`) || sent == nil || sent.UserID != "qa-user" || sent.Token != "" {
		t.Fatalf("empty: %s %+v", resp, sent)
	}
}

func TestVoIPTokenThatIsNotJSONStaysHere(t *testing.T) {
	resp, sent := voipTokenRequest(t, `{"token":`)
	if strings.Contains(resp, `"errCode":0`) || sent != nil {
		t.Fatalf("response %s, IM request %+v", resp, sent)
	}
}
