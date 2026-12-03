package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestE2EEMembersBeforeConversationExists(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"errCode": 1004, "errMsg": "RecordNotFoundError"})
	}))
	defer server.Close()
	im := e2eeOpenIM{api: e2eeTestIM{}, url: server.URL}
	for _, tc := range []struct {
		name, conversationID string
		want                 []string
		fail                 bool
	}{
		{"chat with oneself", "si_alice_alice", []string{"alice"}, false},
		{"friend", "si_alice_bob", []string{"alice", "bob"}, false},
		{"stranger", "si_alice_carol", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := im.members(context.Background(), "alice", tc.conversationID)
			if (err != nil) != tc.fail {
				t.Fatalf("got error %v want fail %v", err, tc.fail)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
			for _, id := range tc.want {
				if !got[id] {
					t.Fatalf("got %v want %v", got, tc.want)
				}
			}
		})
	}
}
