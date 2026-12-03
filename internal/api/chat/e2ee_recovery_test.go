package chat

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/tools/errs"
)

type sensitiveHTTPPanic struct{ formatted *bool }

func (p sensitiveHTTPPanic) String() string {
	*p.formatted = true
	return "sensitive-http-panic-fixture"
}

func TestE2EERecoveryDoesNotExposePanicHeadersOrBody(t *testing.T) {
	for _, fromMiddleware := range []bool{false, true} {
		var outerLog bytes.Buffer
		formatted, reachedAfter := false, false
		router := gin.New()
		router.Use(gin.RecoveryWithWriter(&outerLog))
		group := router.Group("/e2ee", recoverE2EERequest)
		fail := func(c *gin.Context) { panic(sensitiveHTTPPanic{&formatted}) }
		if fromMiddleware {
			group.Use(fail)
		}
		group.POST("/fixture", fail, func(c *gin.Context) { reachedAfter = true })
		req := httptest.NewRequest(http.MethodPost, "/e2ee/fixture", strings.NewReader("sensitive-body-fixture"))
		req.Header.Set("token", "sensitive-token-fixture")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		var result struct {
			ErrCode int `json:"errCode"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil || result.ErrCode != errs.ErrInternalServer.Code() {
			t.Fatal("panic did not become the standard internal-error envelope")
		}
		if formatted || reachedAfter || outerLog.Len() != 0 || strings.Contains(resp.Body.String(), "sensitive-") {
			t.Fatal("panic escaped the E2EE recovery boundary")
		}
	}
}

func TestE2EERecoveryPreservesSuccessAndOtherRoutes(t *testing.T) {
	var outerLog bytes.Buffer
	router := gin.New()
	router.Use(gin.RecoveryWithWriter(&outerLog))
	router.POST("/e2ee/fixture", recoverE2EERequest, func(c *gin.Context) { c.String(http.StatusOK, "success") })
	router.POST("/ordinary", func(c *gin.Context) { panic("ordinary-panic-fixture") })
	ok := httptest.NewRecorder()
	router.ServeHTTP(ok, httptest.NewRequest(http.MethodPost, "/e2ee/fixture", nil))
	if ok.Code != http.StatusOK || ok.Body.String() != "success" || outerLog.Len() != 0 {
		t.Fatal("successful handler changed")
	}
	failed := httptest.NewRecorder()
	router.ServeHTTP(failed, httptest.NewRequest(http.MethodPost, "/ordinary", nil))
	if failed.Code != http.StatusInternalServerError || !strings.Contains(outerLog.String(), "ordinary-panic-fixture") {
		t.Fatal("unrelated recovery changed")
	}
}
