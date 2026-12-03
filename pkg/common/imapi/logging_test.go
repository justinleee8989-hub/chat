package imapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/errs"
)

type privateAPIMaterial struct{ formatted *bool }

func (p privateAPIMaterial) String() string { *p.formatted = true; return "sensitive-payload-fixture" }
func (p privateAPIMaterial) Error() string  { return p.String() }

func TestAPILogFieldsExcludePrivateMaterialsAndPreserveOrdinaryCalls(t *testing.T) {
	formatted := false
	material := &privateAPIMaterial{&formatted}
	original := context.Background()
	private, cancel := context.WithCancel(WithRedactedLogs(original))
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		path string
	}{
		{private, "/msg/send_business_notification"},
		{context.WithoutCancel(private), "/msg/pull_msg_by_seq"},
		{original, "/auth/get_admin_token"},
		{original, "/auth/get_user_token"},
	} {
		fields, err := apiLogFields(tc.ctx, tc.path, time.Second, material, material, material)
		if !reflect.DeepEqual(fields, []any{"api", tc.path, "duration", time.Second}) || formatted {
			t.Fatal("private payload retained in log fields or formatted")
		}
		var coded errs.CodeError
		if !errors.As(err, &coded) || coded.Code() != errs.ServerInternalError || coded.Msg() != "E2EE request failed" || coded.Detail() != "" {
			t.Fatal("raw upstream error retained")
		}
		_, success := apiLogFields(tc.ctx, tc.path, time.Second, material, material, nil)
		if success != nil {
			t.Fatal("successful response changed")
		}
	}
	fields, err := apiLogFields(original, "/user/fixture", time.Second, material, material, material)
	if len(fields) != 8 || fields[5] != material || fields[7] != material || err != material || formatted {
		t.Fatal("redacted child context changed an ordinary caller")
	}
}

func TestRedactedAPICallsPreserveWirePayloadAndDropErrorDetails(t *testing.T) {
	type request struct {
		Payload string `json:"payload"`
	}
	type response struct {
		Token string `json:"token"`
	}
	for _, query := range []bool{false, true} {
		for _, mode := range []string{"success", "business", "malformed"} {
			t.Run(mode+map[bool]string{false: "/post", true: "/query"}[query], func(t *testing.T) {
				var called atomic.Bool
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					called.Store(true)
					var body request
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Payload != "sensitive-wire-fixture" {
						t.Error("redaction changed the wire payload")
					}
					if query && r.URL.Query().Get("fixture") != "sensitive-query" {
						t.Error("query changed")
					}
					switch mode {
					case "success":
						_, _ = w.Write([]byte(`{"errCode":0,"data":{"token":"sensitive-result-fixture"}}`))
					case "business":
						_, _ = w.Write([]byte(`{"errCode":20220,"errMsg":"sensitive-upstream","errDlt":"sensitive-material"}`))
					default:
						_, _ = w.Write([]byte("sensitive-invalid-json"))
					}
				}))
				defer server.Close()
				api := NewApiCaller[request, response]("/fixture")
				ctx := WithRedactedLogs(context.Background())
				var result *response
				var err error
				if query {
					result, err = api.CallWithQuery(ctx, server.URL, &request{Payload: "sensitive-wire-fixture"}, map[string]string{"fixture": "sensitive-query"})
				} else {
					result, err = api.Call(ctx, server.URL, &request{Payload: "sensitive-wire-fixture"})
				}
				if !called.Load() {
					t.Fatal("upstream was not reached")
				}
				if mode == "success" {
					if err != nil || result == nil || result.Token != "sensitive-result-fixture" {
						t.Fatal("successful response changed")
					}
					return
				}
				var coded errs.CodeError
				if result != nil || !errors.As(err, &coded) || strings.Contains(err.Error(), "sensitive-") {
					t.Fatal("upstream error escaped redaction")
				}
				expected := errs.ServerInternalError
				if mode == "business" {
					expected = eerrs.ErrKeyVersionStale.Code()
				}
				if coded.Code() != expected || coded.Detail() != "" {
					t.Fatal("numeric code changed or detail leaked")
				}
			})
		}
	}
}
