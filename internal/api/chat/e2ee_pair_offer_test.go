package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/openimsdk/chat/internal/api/util"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"google.golang.org/grpc"
)

type memoryPairOffers struct{ kept map[string][]byte }

func (m *memoryPairOffers) save(_ context.Context, key string, info []byte) error {
	if m.kept == nil {
		m.kept = map[string][]byte{}
	}
	m.kept[key] = info
	return nil
}

func (m *memoryPairOffers) load(_ context.Context, key string) ([]byte, error) {
	return m.kept[key], nil
}

func offerBody(device any) string {
	raw, _ := json.Marshal(map[string]any{"deviceID": "new-phone", "sessionID": strings.Repeat("cd", 32), "kind": "offer", "payload": make([]byte, 32), "device": device})
	return string(raw)
}

func offerInfo(t *testing.T, data json.RawMessage) *pairOfferInfo {
	t.Helper()
	var result struct {
		Offer *pairOfferInfo `json:"offer"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result.Offer
}

func offerRouter(api *Api) func(path, user, body string) (int, json.RawMessage) {
	r := pairingRouter(api)
	r.POST("/offer", api.E2EEDevicePairOffer)
	return func(path, user, body string) (int, json.RawMessage) { return post(r, path, user, body) }
}

func TestATrustedDeviceSeesWhoSentAnOffer(t *testing.T) {
	offers := &memoryPairOffers{}
	api := &Api{chatClient: pairingChat{}, pairInbox: &memoryPairInbox{}, pairOffers: offers, Api: &util.Api{}}
	api.places = fixedPlace("广东 深圳\n")
	call := offerRouter(api)
	if code, _ := call("/signal", "alice", offerBody(map[string]string{"model": " iPhone 15\u0000 ", "os": "iOS 18.2"})); code != 0 {
		t.Fatalf("offer refused: %d", code)
	}
	_, data := call("/offer", "alice", `{"sessionID":"`+strings.Repeat("cd", 32)+`"}`)
	info := offerInfo(t, data)
	// httptest's peer is 192.0.2.1.
	if info == nil || info.DeviceID != "new-phone" || info.Model != "iPhone 15" || info.OS != "iOS 18.2" || info.IP != "192.0.2.1" || info.Location != "广东 深圳" {
		t.Fatalf("info = %+v", info)
	}
	if _, data := call("/offer", "mallory", `{"sessionID":"`+strings.Repeat("cd", 32)+`"}`); offerInfo(t, data) != nil {
		t.Fatal("another account saw the offer")
	}
	if _, data := call("/offer", "alice", `{"sessionID":"`+strings.Repeat("ef", 32)+`"}`); offerInfo(t, data) != nil {
		t.Fatal("an unknown session has info")
	}
}

func TestAnOfferWithoutDeviceDetailsStillRelays(t *testing.T) {
	offers := &memoryPairOffers{}
	call := offerRouter(&Api{chatClient: pairingChat{}, pairOffers: offers, Api: &util.Api{}})
	if code, _ := call("/signal", "alice", offerBody(nil)); code != 0 {
		t.Fatalf("offer refused: %d", code)
	}
	_, data := call("/offer", "alice", `{"sessionID":"`+strings.Repeat("cd", 32)+`"}`)
	if info := offerInfo(t, data); info == nil || info.Model != "" || info.OS != "" {
		t.Fatalf("info = %+v", info)
	}
	// Not an offer: nothing filed.
	offers.kept = nil
	call("/signal", "alice", signalBody("nonce", "new-phone"))
	if len(offers.kept) != 0 {
		t.Fatal("a nonce was filed as an offer")
	}
}

func TestPairOfferRejectsBadSessions(t *testing.T) {
	call := offerRouter(&Api{pairOffers: &memoryPairOffers{}})
	for _, body := range []string{`{}`, `{"sessionID":"x"}`, `{"sessionID":"` + strings.Repeat("CD", 32) + `"}`} {
		if code, _ := call("/offer", "alice", body); code == 0 {
			t.Fatalf("%s accepted", body)
		}
	}
}

func TestDeviceTextAndIP(t *testing.T) {
	if got := deviceText(strings.Repeat("长", 60)); len([]rune(got)) != pairOfferTextLimit {
		t.Fatalf("not cut: %d", len([]rune(got)))
	}
	if got := deviceText("Pixel\t8‮ Pro"); got != "Pixel 8 Pro" {
		t.Fatalf("got %q", got)
	}
	for in, want := range map[string]string{" 113.88.12.34": "113.88.12.34", "2408:8456:1:2::3": "2408:8456:1:2::3", "::ffff:10.1.2.3": "10.1.2.3", "nope": ""} {
		if got := plainIP(in); got != want {
			t.Fatalf("plainIP(%s) = %q, want %q", in, got, want)
		}
	}
}

type fixedPlace string

func (p fixedPlace) locate(string) string { return string(p) }

// relayAfterFiling checks, as the relay, that who sent the offer is already filed.
type relayAfterFiling struct {
	pairingChat
	offers *memoryPairOffers
	filed  *bool
}

func (r relayAfterFiling) E2EEDevicePairSignal(ctx context.Context, req *chatpb.E2EEDevicePairSignalReq, opts ...grpc.CallOption) (*chatpb.E2EEDevicePairSignalResp, error) {
	*r.filed = r.offers.kept[pairOfferKey("alice", req.SessionID)] != nil
	return r.pairingChat.E2EEDevicePairSignal(ctx, req, opts...)
}

func TestAnOfferIsFiledBeforeItGoesOut(t *testing.T) {
	offers := &memoryPairOffers{}
	var filed bool
	call := offerRouter(&Api{chatClient: relayAfterFiling{offers: offers, filed: &filed}, pairOffers: offers, Api: &util.Api{}})
	if code, _ := call("/signal", "alice", offerBody(map[string]string{"model": "iPhone 15"})); code != 0 {
		t.Fatalf("offer refused: %d", code)
	}
	if !filed {
		t.Fatal("the offer went out before who sent it was filed")
	}
}
