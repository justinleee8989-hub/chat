package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestE2EEDeviceChangeNoticeOnlyTargetsOwner(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var notice e2eeNotice
		if err := json.NewDecoder(r.Body).Decode(&notice); err != nil {
			t.Error(err)
			return
		}
		if r.URL.Path != "/msg/send_business_notification" || notice.Key != "xim.e2ee.devices" || notice.RecvUserID != "owner" || notice.SendUserID != "admin" || notice.ReliabilityLevel != 2 {
			t.Errorf("unexpected device notice: %+v", notice)
		}
		var payload map[string]string
		if err := json.Unmarshal([]byte(notice.Data), &payload); err != nil || len(payload) != 1 || payload["userID"] != "owner" {
			t.Errorf("invalid device notice payload: %v %v", payload, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errCode":0,"data":{}}`))
	}))
	defer upstream.Close()
	if err := (e2eeOpenIM{api: e2eeTestIM{}, url: upstream.URL, admin: "admin"}).sendHint(context.Background(), "owner", "xim.e2ee.devices", map[string]string{"userID": "owner"}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("got %d device notices", calls.Load())
	}
}

func TestDeviceChangeNoticeSurvivesTheRequestAndOmitsItsPayloadFromLogs(t *testing.T) {
	delivered := make(chan e2eeNotice, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var notice e2eeNotice
		if err := json.NewDecoder(r.Body).Decode(&notice); err != nil {
			t.Error(err)
			return
		}
		delivered <- notice
		_, _ = w.Write([]byte(`{"errCode":0,"data":{}}`))
	}))
	defer upstream.Close()
	im := e2eeOpenIM{api: e2eeTestIM{}, url: upstream.URL, admin: "admin"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	im.notifyDevicesChanged(ctx, "owner")
	select {
	case notice := <-delivered:
		if notice.Key != "xim.e2ee.devices" || notice.RecvUserID != "owner" || notice.ReliabilityLevel != 2 {
			t.Fatalf("unexpected hint %+v", notice)
		}
		notice.Data = "sensitive-ciphertext"
		if strings.Contains(notice.String(), notice.Data) {
			t.Fatal("notice logging leaked its payload")
		}
		wire, err := json.Marshal(notice)
		if err != nil || !strings.Contains(string(wire), notice.Data) {
			t.Fatal("logging redaction changed wire payload")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("device notice did not survive the request's cancellation")
	}
}
