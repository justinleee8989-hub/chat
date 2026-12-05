package chat

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/db/database"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
)

func TestPairingOnlyRelaysToSameAccountAtCurrentVersion(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var notice e2eeNotice
		if err := json.NewDecoder(r.Body).Decode(&notice); err != nil {
			t.Fatal(err)
		}
		if notice.Key != "xim.e2ee.pair" || notice.RecvUserID != "owner" || notice.ReliabilityLevel != 1 {
			t.Errorf("unexpected notice: %+v", notice)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(notice.Data), &payload); err != nil || payload["deviceID"] != "new" || payload["userID"] != "owner" {
			t.Errorf("unexpected payload %v", payload)
		}
		_, _ = w.Write([]byte(`{"errCode":0,"data":{}}`))
	}))
	defer upstream.Close()
	store := &rekeyFenceStore{}
	keys := newMemGroupKeys()
	keys.accounts["owner"] = chatdb.E2EEAccountKey{UserID: "owner", AEKs: []chatdb.E2EEAccountAEK{{Version: 2}, {Version: 3}}}
	srv := &chatSvr{e2ee: store, groupKeys: keys, e2eeIM: e2eeOpenIM{api: e2eeTestIM{}, url: upstream.URL, admin: "admin"}}
	ctx := fenceContext()
	data := make([]byte, 128)
	binary.BigEndian.PutUint64(data, 3)
	req := &chatpb.E2EEDevicePairReq{DeviceID: "phone", RecipientDeviceID: "new", RequestID: strings.Repeat("a", 64), KeyVersion: 3, Envelope: data}
	if _, err := srv.E2EEDevicePair(ctx, req); err != nil {
		t.Fatal(err)
	}
	// The account moved to a newer AEK: an approval sealed at version 3 is stale.
	keys.accounts["owner"] = chatdb.E2EEAccountKey{UserID: "owner", AEKs: []chatdb.E2EEAccountAEK{{Version: 3}, {Version: 4}}}
	if _, err := srv.E2EEDevicePair(ctx, req); err == nil {
		t.Fatal("allowed stale version")
	}
	keys.accounts["owner"] = chatdb.E2EEAccountKey{UserID: "owner", AEKs: []chatdb.E2EEAccountAEK{{Version: 3}}}
	store.targetRevoked = true
	req.DeviceID = "lost"
	if _, err := srv.E2EEDevicePair(ctx, req); err == nil {
		t.Fatal("allowed revoked authorizer")
	}
	if calls != 1 {
		t.Fatalf("got %d relay calls", calls)
	}
}

func TestPairingSignalsRelayTheHandshakeAndOnlyActiveDevicesAnswer(t *testing.T) {
	var kinds []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var notice e2eeNotice
		if err := json.NewDecoder(r.Body).Decode(&notice); err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(notice.Data), &payload); err != nil || notice.Key != "xim.e2ee.pair.signal" || notice.RecvUserID != "owner" || payload["userID"] != "owner" {
			t.Errorf("unexpected signal %q %v", notice.Key, payload)
		}
		kinds = append(kinds, payload["kind"].(string))
		_, _ = w.Write([]byte(`{"errCode":0,"data":{}}`))
	}))
	defer upstream.Close()
	store := &rekeyFenceStore{}
	keys := newMemGroupKeys()
	keys.accounts["owner"] = chatdb.E2EEAccountKey{UserID: "owner", AEKs: []chatdb.E2EEAccountAEK{{Version: 2}, {Version: 3}}}
	srv := &chatSvr{e2ee: store, groupKeys: keys, e2eeIM: e2eeOpenIM{api: e2eeTestIM{}, url: upstream.URL, admin: "admin"}}
	ctx := fenceContext()
	session := strings.Repeat("b", 64)
	hash := make([]byte, 32)
	for _, req := range []*chatpb.E2EEDevicePairSignalReq{
		{DeviceID: "new", SessionID: session, Kind: "offer", Payload: hash},
		{DeviceID: "phone", ToDeviceID: "new", SessionID: session, Kind: "nonce", Payload: hash},
		{DeviceID: "new", ToDeviceID: "phone", SessionID: session, Kind: "reveal", Payload: []byte("xim-pair:v1:{}")},
		{DeviceID: "phone", ToDeviceID: "new", SessionID: session, Kind: "close", Payload: hash},
		{DeviceID: "new", SessionID: session, Kind: "withdraw", Payload: hash},
	} {
		if _, err := srv.E2EEDevicePairSignal(ctx, req); err != nil {
			t.Fatalf("%s: %v", req.Kind, err)
		}
	}
	for _, req := range []*chatpb.E2EEDevicePairSignalReq{
		{DeviceID: "new", ToDeviceID: "phone", SessionID: session, Kind: "offer", Payload: hash},
		{DeviceID: "new", SessionID: session, Kind: "reveal", Payload: hash},
		{DeviceID: "phone", ToDeviceID: "new", SessionID: session, Kind: "nonce", Payload: hash[:16]},
		{DeviceID: "new", SessionID: strings.ToUpper(session), Kind: "offer", Payload: hash},
		{DeviceID: "new", SessionID: session, Kind: "approve", Payload: hash},
		{DeviceID: "new", ToDeviceID: "new", SessionID: session, Kind: "nonce", Payload: hash},
		{DeviceID: "phone", SessionID: session, Kind: "close", Payload: hash},
		{DeviceID: "phone", ToDeviceID: "new", SessionID: session, Kind: "close", Payload: hash[:16]},
		{DeviceID: "new", ToDeviceID: "phone", SessionID: session, Kind: "withdraw", Payload: hash},
		{DeviceID: "new", SessionID: session, Kind: "withdraw", Payload: hash[:16]},
	} {
		if _, err := srv.E2EEDevicePairSignal(ctx, req); err == nil {
			t.Fatalf("accepted malformed %s signal", req.Kind)
		}
	}
	store.targetRevoked = true
	if _, err := srv.E2EEDevicePairSignal(ctx, &chatpb.E2EEDevicePairSignalReq{DeviceID: "lost", ToDeviceID: "new", SessionID: session, Kind: "nonce", Payload: hash}); err == nil {
		t.Fatal("a revoked device answered a pairing offer")
	}
	if _, err := srv.E2EEDevicePairSignal(ctx, &chatpb.E2EEDevicePairSignalReq{DeviceID: "lost", ToDeviceID: "new", SessionID: session, Kind: "close", Payload: hash}); err == nil {
		t.Fatal("a revoked device closed a pairing request")
	}
	if strings.Join(kinds, ",") != "offer,nonce,reveal,close,withdraw" {
		t.Fatalf("relayed %v", kinds)
	}
}

type rekeyFenceStore struct {
	database.E2EEDatabaseInterface
	targetRevoked bool
}

func (s *rekeyFenceStore) CheckActiveDevice(_ context.Context, _, device string) error {
	if s.targetRevoked && device == "lost" {
		return eerrs.ErrDeviceRevoked
	}
	return nil
}

func fenceContext() context.Context {
	ctx := context.WithValue(context.Background(), constant.RpcOpUserID, "owner")
	return context.WithValue(ctx, constant.RpcOpUserType, []string{"1"})
}

func (s *rekeyFenceStore) TouchActiveDevice(ctx context.Context, user, device string) error {
	return s.CheckActiveDevice(ctx, user, device)
}
