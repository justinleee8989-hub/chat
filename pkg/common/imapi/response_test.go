package imapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openimsdk/tools/errs"
)

func TestAPIResponseRequiresExplicitCodeAndSuccessfulHTTPStatus(t *testing.T) {
	for _, query := range []bool{false, true} {
		for _, tc := range []struct {
			name, body string
			status     int
		}{
			{"missing", `{"data":{}}`, 200},
			{"null", `{"errCode":null}`, 200},
			{"string", `{"errCode":"20208"}`, 200},
			{"negative", `{"errCode":-1}`, 200},
			{"fraction", `{"errCode":0.5}`, 200},
			{"overflow", `{"errCode":4294967296}`, 200},
			{"status", `{"errCode":0,"data":{}}`, 500},
		} {
			t.Run(tc.name+map[bool]string{false: "/post", true: "/query"}[query], func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer server.Close()
				call := NewApiCaller[struct{}, struct{}]("/fixture")
				ctx := WithRedactedLogs(context.Background())
				var err error
				if query {
					_, err = call.CallWithQuery(ctx, server.URL, &struct{}{}, nil)
				} else {
					_, err = call.Call(ctx, server.URL, &struct{}{})
				}
				if err == nil {
					t.Fatal("invalid response accepted")
				}
				var coded errs.CodeError
				if !errors.As(err, &coded) || coded.Msg() != "E2EE request failed" {
					t.Fatal("invalid response escaped redaction")
				}
			})
		}
	}
}

func TestAPIResponseRetainsBusinessCodeAndPermitsNoOutputSuccess(t *testing.T) {
	for _, status := range []int{200, 500} {
		_, err := decodeAPIResponse[struct{}]([]byte(`{"errCode":20208,"errMsg":"fixture"}`), status)
		var coded errs.CodeError
		if !errors.As(err, &coded) || coded.Code() != 20208 {
			t.Fatal("business code lost")
		}
	}
	if _, err := decodeAPIResponse[struct{}]([]byte(`{"errCode":0}`), 200); err != nil {
		t.Fatal("no-output operation rejected", err)
	}
}

func TestRequiredAPIReadersRejectMissingDataInsteadOfPanicking(t *testing.T) {
	for _, body := range []string{`{"errCode":0,"data":null}`, `{"errCode":0}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		t.Cleanup(server.Close)
		c := &Caller{imApi: server.URL}
		ctx := WithRedactedLogs(context.Background())
		if _, err := c.GetAdminTokenServer(ctx, "owner"); err == nil {
			t.Fatal("missing admin token accepted")
		}
		if _, err := c.GetUserToken(ctx, "owner", 1); err == nil {
			t.Fatal("missing user token accepted")
		}
		if _, err := c.FindGroupInfo(ctx, []string{"team"}); err == nil {
			t.Fatal("missing group payload accepted")
		}
		if _, err := c.FriendUserIDs(ctx, "owner"); err == nil {
			t.Fatal("missing friend payload accepted")
		}
	}
}
