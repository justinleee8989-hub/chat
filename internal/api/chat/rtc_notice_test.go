package chat

import (
	"encoding/json"
	"strings"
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

func TestOnlyAOneToOneCallRingingIsPushedOffline(t *testing.T) {
	ringing, err := rtcNoticeRequests(rtcauthority.CallNotice{Room: "imcall-1", Status: "ringing", Users: []string{"b"}}, []string{"b"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	push := ringing[0].OfflinePushInfo
	if push == nil || push.Ex != `{"kind":"call"}` || push.IOSBadgeCount {
		t.Fatalf("ringing push: %+v", push)
	}
	body, _ := json.Marshal(ringing[0])
	var sent map[string]any
	_ = json.Unmarshal(body, &sent)
	if p, ok := sent["offlinePushInfo"].(map[string]any); !ok || p["ex"] != `{"kind":"call"}` || p["iOSPushSound"] != "default" {
		t.Fatalf("sent: %s", body)
	}
	for _, notice := range []rtcauthority.CallNotice{
		{Room: "imcall-1", Status: "accepted", Users: []string{"a", "b"}},
		{Room: "imcall-1", Status: "ended", Users: []string{"a", "b"}},
		{Room: "imcall-2", Status: "ringing", GroupID: "g1"},
	} {
		requests, err := rtcNoticeRequests(notice, []string{"a", "b"}, "admin")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range requests {
			body, _ := json.Marshal(r)
			if r.OfflinePushInfo != nil || strings.Contains(string(body), "offlinePushInfo") {
				t.Fatalf("%s pushed offline: %s", notice.Status, body)
			}
		}
	}
}
