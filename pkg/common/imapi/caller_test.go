package imapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/openimsdk/protocol/constant"
)

// A password reset has no user token, so SignOut ends the sessions with the OpenIM admin token.
func TestSignOutEndsTheUsersSessionsAsAdmin(t *testing.T) {
	var (
		mu       sync.Mutex
		tokens   []string
		adminFor string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/auth/get_admin_token":
			adminFor = r.Header.Get(constant.Token)
			_, _ = w.Write([]byte(`{"errCode":0,"data":{"token":"admin-token","expireTimeSeconds":600}}`))
		case "/auth/force_logout":
			tokens = append(tokens, r.Header.Get(constant.Token))
			_, _ = w.Write([]byte(`{"errCode":0,"data":{}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	if err := New(server.URL, "secret", "imAdmin").SignOut(context.Background(), "alice"); err != nil {
		t.Fatal(err)
	}
	if adminFor != "" {
		t.Fatalf("admin token requested with a token %q", adminFor)
	}
	if len(tokens) != len(constant.PlatformID2Name) {
		t.Fatalf("signed out on %d platforms; want %d", len(tokens), len(constant.PlatformID2Name))
	}
	for _, token := range tokens {
		if token != "admin-token" {
			t.Fatalf("signed out with token %q; want the admin token", token)
		}
	}
}
