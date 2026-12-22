package chat

import (
	"encoding/json"
	"testing"

	"github.com/openimsdk/chat/pkg/common/rtcauthority"
)

func TestRTCNoticeRequestsGoOnlineOnlyToEachUserOnce(t *testing.T) {
	notice := rtcauthority.CallNotice{Room: "imcall-1", Status: "accepted", Users: []string{"a", "b"}}
	requests, err := rtcNoticeRequests(notice, []string{"a", "", "b", "a"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || requests[0].RecvUserID != "a" || requests[1].RecvUserID != "b" {
		t.Fatalf("requests: %+v", requests)
	}
	for _, r := range requests {
		if r.Key != rtcCallNotificationKey || r.ReliabilityLevel != 1 || r.SendMsg || r.SendUserID != "admin" {
			t.Fatalf("request: %+v", r)
		}
	}
	// The app reads only the room and its status (and the group, for a card); who else was told stays out.
	var data map[string]any
	if err := json.Unmarshal([]byte(requests[0].Data), &data); err != nil {
		t.Fatal(err)
	}
	if len(data) != 2 || data["room"] != "imcall-1" || data["status"] != "accepted" {
		t.Fatalf("data: %v", data)
	}
}
