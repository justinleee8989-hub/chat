package chat

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	chatconstant "github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"google.golang.org/grpc"
)

type memoryPairInbox struct {
	kept map[string][]string
	fail error
}

func (m *memoryPairInbox) put(_ context.Context, key string, notice []byte) error {
	if m.fail != nil {
		return m.fail
	}
	if m.kept == nil {
		m.kept = map[string][]string{}
	}
	m.kept[key] = append(m.kept[key], string(notice))
	if len(m.kept[key]) > pairInboxLimit {
		m.kept[key] = m.kept[key][len(m.kept[key])-pairInboxLimit:]
	}
	return nil
}

func (m *memoryPairInbox) take(_ context.Context, key string) ([]string, error) {
	kept := m.kept[key]
	delete(m.kept, key)
	return kept, nil
}

type pairingChat struct {
	chatpb.ChatClient
	err error
}

func (p pairingChat) E2EEDevicePair(context.Context, *chatpb.E2EEDevicePairReq, ...grpc.CallOption) (*chatpb.E2EEDevicePairResp, error) {
	return &chatpb.E2EEDevicePairResp{}, p.err
}

func (p pairingChat) E2EEDevicePairSignal(context.Context, *chatpb.E2EEDevicePairSignalReq, ...grpc.CallOption) (*chatpb.E2EEDevicePairSignalResp, error) {
	return &chatpb.E2EEDevicePairSignalResp{}, p.err
}

type tokenCaller struct {
	imapi.CallerInterface
	platforms []int32
}

func (t *tokenCaller) ImAdminTokenWithDefaultAdmin(context.Context) (string, error) {
	return "admin", nil
}

func (t *tokenCaller) GetUserToken(_ context.Context, userID string, platform int32) (string, error) {
	t.platforms = append(t.platforms, platform)
	return "im-" + userID, nil
}

func pairingRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.ContextWithFallback = true
	r.POST("/pair", api.E2EEDevicePair)
	r.POST("/signal", api.E2EEDevicePairSignal)
	r.POST("/inbox", api.E2EEDevicePairInbox)
	r.POST("/im_token", api.IMToken)
	return r
}

func post(r *gin.Engine, path, user, body string) (int, json.RawMessage) {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	if user != "" {
		req = req.WithContext(mctx.WithOpUserID(req.Context(), user, chatconstant.NormalUser))
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var response struct {
		ErrCode int             `json:"errCode"`
		Data    json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	return response.ErrCode, response.Data
}

func pairBody() string {
	envelope := make([]byte, 128)
	binary.BigEndian.PutUint64(envelope, 3)
	raw, _ := json.Marshal(map[string]any{"deviceID": "old-phone", "recipientDeviceID": "new-phone", "requestID": strings.Repeat("ab", 32), "envelope": envelope, "keyVersion": 3})
	return string(raw)
}

func signalBody(kind, to string) string {
	raw, _ := json.Marshal(map[string]any{"deviceID": "old-phone", "toDeviceID": to, "sessionID": strings.Repeat("cd", 32), "kind": kind, "payload": make([]byte, 32)})
	return string(raw)
}

func inboxNotices(t *testing.T, data json.RawMessage) []pairNotice {
	t.Helper()
	var result struct {
		Notices []pairNotice `json:"notices"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result.Notices
}

func TestPairingRepliesWaitInTheRecipientsInboxOnce(t *testing.T) {
	inbox := &memoryPairInbox{}
	r := pairingRouter(&Api{chatClient: pairingChat{}, pairInbox: inbox})
	if code, _ := post(r, "/signal", "alice", signalBody("nonce", "new-phone")); code != 0 {
		t.Fatalf("nonce refused: %d", code)
	}
	if code, _ := post(r, "/pair", "alice", pairBody()); code != 0 {
		t.Fatalf("approval refused: %d", code)
	}
	// A request the trusted device voided: the waiting device must hear of it too.
	if code, _ := post(r, "/signal", "alice", signalBody("close", "new-phone")); code != 0 {
		t.Fatalf("close refused: %d", code)
	}
	// An offer is a broadcast and a reveal goes to a device on OpenIM: nobody's inbox.
	if code, _ := post(r, "/signal", "alice", signalBody("offer", "")); code != 0 {
		t.Fatalf("offer refused: %d", code)
	}
	reveal, _ := json.Marshal(map[string]any{"deviceID": "new-phone", "toDeviceID": "old-phone", "sessionID": strings.Repeat("cd", 32), "kind": "reveal", "payload": make([]byte, 64)})
	if code, _ := post(r, "/signal", "alice", string(reveal)); code != 0 {
		t.Fatalf("reveal refused: %d", code)
	}
	if len(inbox.kept) != 1 {
		t.Fatalf("kept for %d devices, want only the new phone", len(inbox.kept))
	}
	// Another account's device of the same ID sees nothing.
	if _, data := post(r, "/inbox", "mallory", `{"deviceID":"new-phone"}`); len(inboxNotices(t, data)) != 0 {
		t.Fatal("another account read the inbox")
	}
	_, data := post(r, "/inbox", "alice", `{"deviceID":"new-phone"}`)
	notices := inboxNotices(t, data)
	if len(notices) != 3 || notices[0].Key != chatpb.E2EEPairSignalNoticeKey || notices[1].Key != chatpb.E2EEPairNoticeKey || notices[2].Key != chatpb.E2EEPairSignalNoticeKey {
		t.Fatalf("notices = %+v", notices)
	}
	// Exactly what the online notice carries, so the device parses both alike.
	var signal map[string]any
	if err := json.Unmarshal([]byte(notices[0].Data), &signal); err != nil || signal["userID"] != "alice" || signal["toDeviceID"] != "new-phone" || signal["kind"] != "nonce" {
		t.Fatalf("signal data = %s", notices[0].Data)
	}
	want, _ := (&chatpb.E2EEDevicePairReq{RecipientDeviceID: "new-phone", RequestID: strings.Repeat("ab", 32), Envelope: func() []byte {
		e := make([]byte, 128)
		binary.BigEndian.PutUint64(e, 3)
		return e
	}(), KeyVersion: 3}).NoticeData("alice")
	if notices[1].Data != string(want) {
		t.Fatalf("approval data = %s, want %s", notices[1].Data, want)
	}
	if _, data := post(r, "/inbox", "alice", `{"deviceID":"new-phone"}`); len(inboxNotices(t, data)) != 0 {
		t.Fatal("inbox handed out twice")
	}
}

func TestPairingInboxKeepsOnlyTheLatest(t *testing.T) {
	inbox := &memoryPairInbox{}
	r := pairingRouter(&Api{chatClient: pairingChat{}, pairInbox: inbox})
	for range pairInboxLimit + 4 {
		post(r, "/signal", "alice", signalBody("nonce", "new-phone"))
	}
	if _, data := post(r, "/inbox", "alice", `{"deviceID":"new-phone"}`); len(inboxNotices(t, data)) != pairInboxLimit {
		t.Fatal("inbox not bounded")
	}
}

func TestARefusedApprovalIsNotKept(t *testing.T) {
	inbox := &memoryPairInbox{}
	r := pairingRouter(&Api{chatClient: pairingChat{err: errors.New("stale key")}, pairInbox: inbox})
	if code, _ := post(r, "/pair", "alice", pairBody()); code == 0 {
		t.Fatal("approval reported as relayed")
	}
	if len(inbox.kept) != 0 {
		t.Fatal("a refused approval was kept")
	}
}

// The relay already reached the online devices; a sender told it failed would
// send it again.
func TestARelayedApprovalSucceedsWhenTheInboxCannotKeepIt(t *testing.T) {
	for name, api := range map[string]*Api{
		"inbox failed": {chatClient: pairingChat{}, pairInbox: &memoryPairInbox{fail: errors.New("redis down")}},
		"no inbox":     {chatClient: pairingChat{}},
	} {
		t.Run(name, func(t *testing.T) {
			if code, _ := post(pairingRouter(api), "/pair", "alice", pairBody()); code != 0 {
				t.Fatalf("relayed approval answered %d", code)
			}
		})
	}
}

func TestPairingInboxRejectsBadRequests(t *testing.T) {
	r := pairingRouter(&Api{chatClient: pairingChat{}, pairInbox: &memoryPairInbox{}})
	for _, body := range []string{`{`, `{"deviceID":""}`, `{"deviceID":"a:b"}`, `{"deviceID":" x"}`} {
		if code, _ := post(r, "/inbox", "alice", body); code == 0 {
			t.Fatalf("accepted %s", body)
		}
	}
	if code, _ := post(r, "/inbox", "", `{"deviceID":"new-phone"}`); code == 0 {
		t.Fatal("anonymous read an inbox")
	}
}

func TestLoginDeferralLeavesTheBodyForTheParser(t *testing.T) {
	for body, want := range map[string]bool{
		`{"account":"a@b.c","deferIM":true}`:  true,
		`{"account":"a@b.c","deferIM":false}`: false,
		`{"account":"a@b.c"}`:                 false,
		`not json`:                            false,
	} {
		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/account/login", strings.NewReader(body))
		got, err := loginDefersIM(c)
		if err != nil || got != want {
			t.Fatalf("%s: deferIM = %v, %v", body, got, err)
		}
		rest, _ := io.ReadAll(c.Request.Body)
		if string(rest) != body {
			t.Fatalf("body consumed: %q", rest)
		}
	}
}

type memoryGrants map[string]string

func (m memoryGrants) put(_ context.Context, key, chatToken string) error {
	m[key] = chatToken
	return nil
}

func (m memoryGrants) matches(_ context.Context, key, chatToken string) (bool, error) {
	kept, ok := m[key]
	return ok && chatToken != "" && kept == chatToken, nil
}

func (m memoryGrants) drop(_ context.Context, key string) error {
	delete(m, key)
	return nil
}

func postToken(r *gin.Engine, user, token, body string) (int, json.RawMessage) {
	req := httptest.NewRequest("POST", "/im_token", strings.NewReader(body))
	req.Header.Set("token", token)
	if user != "" {
		req = req.WithContext(mctx.WithOpUserID(req.Context(), user, chatconstant.NormalUser))
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var response struct {
		ErrCode int             `json:"errCode"`
		Data    json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	return response.ErrCode, response.Data
}

func TestIMTokenIsOnlyForTheSignInThatDeferredIt(t *testing.T) {
	caller := &tokenCaller{}
	grants := memoryGrants{}
	api := &Api{imApiCaller: caller, imTokenGrants: grants}
	r := pairingRouter(api)
	// No deferred sign-in: a chat token alone does not mint IM tokens.
	if code, _ := postToken(r, "alice", "chat-1", `{"platform":1}`); code == 0 {
		t.Fatal("a chat token alone got an IM token")
	}
	if err := api.grantIMToken(context.Background(), "alice", 1, "chat-1"); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"platform":0}`, `{"platform":99}`, `{`, `{"platform":2}`} {
		if code, _ := postToken(r, "alice", "chat-1", body); code == 0 {
			t.Fatalf("accepted %s", body)
		}
	}
	if code, _ := postToken(r, "alice", "chat-other", `{"platform":1}`); code == 0 {
		t.Fatal("another chat token used the grant")
	}
	if code, _ := postToken(r, "", "chat-1", `{"platform":1}`); code == 0 {
		t.Fatal("anonymous got an IM token")
	}
	if len(caller.platforms) != 0 {
		t.Fatal("a refused request reached OpenIM")
	}
	code, data := postToken(r, "alice", "chat-1", `{"platform":1}`)
	var result struct {
		IMToken string `json:"imToken"`
	}
	_ = json.Unmarshal(data, &result)
	if code != 0 || result.IMToken != "im-alice" || len(caller.platforms) != 1 || caller.platforms[0] != 1 {
		t.Fatalf("code %d, token %q, platforms %v", code, result.IMToken, caller.platforms)
	}
	// Used up: the same sign-in cannot take another and sign the other device out again.
	if code, _ := postToken(r, "alice", "chat-1", `{"platform":1}`); code == 0 {
		t.Fatal("grant used twice")
	}
}
