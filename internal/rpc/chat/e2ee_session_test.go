package chat

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"testing"
	"time"

	constantpb "github.com/openimsdk/protocol/constant"
	"go.mongodb.org/mongo-driver/mongo"
	"google.golang.org/grpc"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/db/database"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	adminpb "github.com/openimsdk/chat/pkg/protocol/admin"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	chatClient "github.com/openimsdk/chat/pkg/rpclient/chat"
)

// sessionTokens is admin-rpc's token states, the only place they are written.
type sessionTokens struct {
	adminpb.AdminClient
	states map[string]int32
}

func (t *sessionTokens) GetUserToken(context.Context, *adminpb.GetUserTokenReq, ...grpc.CallOption) (*adminpb.GetUserTokenResp, error) {
	copied := map[string]int32{}
	for token, state := range t.states {
		copied[token] = state
	}
	return &adminpb.GetUserTokenResp{TokensMap: copied}, nil
}

func (t *sessionTokens) ApproveToken(_ context.Context, req *adminpb.ApproveTokenReq, _ ...grpc.CallOption) (*adminpb.ApproveTokenResp, error) {
	state, ok := t.states[req.Token]
	if ok && state == constant.PendingChatToken {
		t.states[req.Token] = constantpb.NormalToken
	}
	return &adminpb.ApproveTokenResp{Approved: ok && t.states[req.Token] == constantpb.NormalToken}, nil
}

type sessionStore struct {
	database.E2EEDatabaseInterface
	account chatdb.E2EEAccount
	devices []chatdb.E2EEDevice
}

func (s *sessionStore) RecoverAccountMutations(context.Context, string) error { return nil }
func (s *sessionStore) TakeAccountSnapshot(context.Context, string) (chatdb.E2EEAccount, error) {
	return s.account, nil
}
func (s *sessionStore) FindPublicAccounts(context.Context, []string) ([]chatdb.E2EEAccount, error) {
	if s.account.UserID == "" {
		return nil, nil
	}
	return []chatdb.E2EEAccount{s.account}, nil
}
func (s *sessionStore) FindDevices(context.Context, []string) ([]chatdb.E2EEDevice, error) {
	return s.devices, nil
}

type sessionChatDatabase struct{ database.ChatDatabaseInterface }

func (sessionChatDatabase) TakeAttributeByUserID(context.Context, string) (*chatdb.Attribute, error) {
	return nil, mongo.ErrNoDocuments
}

type sessionWorld struct {
	srv    *chatSvr
	tokens *sessionTokens
	store  *sessionStore
	dsk    ed25519.PrivateKey
}

func newSessionWorld(t *testing.T) *sessionWorld {
	t.Helper()
	ssk := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32))
	dsk := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, 32))
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, 32))
	issued := time.UnixMilli(1767225600000).UTC()
	device := func(id string, key ed25519.PrivateKey, status int32) chatdb.E2EEDevice {
		dskPub := key.Public().(ed25519.PublicKey)
		encPub := bytes.Repeat([]byte{4}, 32)
		body, err := chatpb.E2EEDeviceCertificateBody("alice", id, dskPub, encPub, issued.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		cert := append(body, ed25519.Sign(ssk, body)...)
		return chatdb.E2EEDevice{UserID: "alice", DeviceID: id, DSKPublicKey: dskPub, EncryptionPublicKey: encPub,
			Certificate: cert, Status: status, CreatedAt: issued}
	}
	store := &sessionStore{
		account: chatdb.E2EEAccount{UserID: "alice", SSKPublicKey: ssk.Public().(ed25519.PublicKey)},
		devices: []chatdb.E2EEDevice{device("phone", dsk, chatdb.E2EEDeviceActive), device("old", other, chatdb.E2EEDeviceActive+1)},
	}
	tokens := &sessionTokens{states: map[string]int32{"pending-token": constant.PendingChatToken}}
	return &sessionWorld{srv: &chatSvr{e2ee: store, Admin: chatClient.NewAdminClient(tokens), Database: sessionChatDatabase{}}, tokens: tokens, store: store, dsk: dsk}
}

func (w *sessionWorld) sign(key ed25519.PrivateKey, device, token string) []byte {
	body, err := chatpb.E2EESessionApprovalBody("alice", device, sha256.Sum256([]byte(token)))
	if err != nil {
		panic(err)
	}
	return ed25519.Sign(key, body)
}

func TestSignInNeedsApprovalOnlyWithAnEncryptionAccount(t *testing.T) {
	w := newSessionWorld(t)
	if need, err := w.srv.signInNeedsApproval(context.Background(), "alice"); err != nil || !need {
		t.Fatalf("account with encryption: need=%v err=%v", need, err)
	}
	w.store.account = chatdb.E2EEAccount{}
	if need, err := w.srv.signInNeedsApproval(context.Background(), "alice"); err != nil || need {
		t.Fatalf("account without encryption: need=%v err=%v", need, err)
	}
}

func TestE2EESessionApproveLetsInTheSignInItsDeviceSigned(t *testing.T) {
	w := newSessionWorld(t)
	req := &chatpb.E2EESessionApproveReq{Token: "pending-token", DeviceID: "phone", Signature: w.sign(w.dsk, "phone", "pending-token")}
	if _, err := w.srv.E2EESessionApprove(userContext("alice"), req); err != nil {
		t.Fatal(err)
	}
	if w.tokens.states["pending-token"] != constantpb.NormalToken {
		t.Fatalf("state = %d", w.tokens.states["pending-token"])
	}
	// Approving again is harmless.
	if _, err := w.srv.E2EESessionApprove(userContext("alice"), req); err != nil {
		t.Fatal(err)
	}
}

func TestE2EESessionApproveRefusesWhatThePasswordAloneCanMake(t *testing.T) {
	cases := map[string]func(w *sessionWorld) *chatpb.E2EESessionApproveReq{
		"a signature by another key": func(w *sessionWorld) *chatpb.E2EESessionApproveReq {
			stranger := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
			return &chatpb.E2EESessionApproveReq{Token: "pending-token", DeviceID: "phone", Signature: w.sign(stranger, "phone", "pending-token")}
		},
		"a signature for another sign-in": func(w *sessionWorld) *chatpb.E2EESessionApproveReq {
			return &chatpb.E2EESessionApproveReq{Token: "pending-token", DeviceID: "phone", Signature: w.sign(w.dsk, "phone", "other-token")}
		},
		"a device that is not registered": func(w *sessionWorld) *chatpb.E2EESessionApproveReq {
			return &chatpb.E2EESessionApproveReq{Token: "pending-token", DeviceID: "tablet", Signature: w.sign(w.dsk, "tablet", "pending-token")}
		},
		"a device that is not active": func(w *sessionWorld) *chatpb.E2EESessionApproveReq {
			old := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, 32))
			return &chatpb.E2EESessionApproveReq{Token: "pending-token", DeviceID: "old", Signature: w.sign(old, "old", "pending-token")}
		},
		"a device the current signing key did not certify": func(w *sessionWorld) *chatpb.E2EESessionApproveReq {
			w.store.account.SSKPublicKey = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{8}, 32)).Public().(ed25519.PublicKey)
			return &chatpb.E2EESessionApproveReq{Token: "pending-token", DeviceID: "phone", Signature: w.sign(w.dsk, "phone", "pending-token")}
		},
		"a sign-in that ended": func(w *sessionWorld) *chatpb.E2EESessionApproveReq {
			delete(w.tokens.states, "pending-token")
			return &chatpb.E2EESessionApproveReq{Token: "pending-token", DeviceID: "phone", Signature: w.sign(w.dsk, "phone", "pending-token")}
		},
		"a kicked sign-in": func(w *sessionWorld) *chatpb.E2EESessionApproveReq {
			w.tokens.states["pending-token"] = constantpb.KickedToken
			return &chatpb.E2EESessionApproveReq{Token: "pending-token", DeviceID: "phone", Signature: w.sign(w.dsk, "phone", "pending-token")}
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			w := newSessionWorld(t)
			req := build(w)
			before := w.tokens.states["pending-token"]
			if _, err := w.srv.E2EESessionApprove(userContext("alice"), req); err == nil {
				t.Fatal("approved")
			}
			if w.tokens.states["pending-token"] != before {
				t.Fatalf("state changed to %d", w.tokens.states["pending-token"])
			}
		})
	}
}
