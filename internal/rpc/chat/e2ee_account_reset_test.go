package chat

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/db/database"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/mongo"
	"google.golang.org/protobuf/proto"
)

// resetJournal is the account journal and device registry of one account, applied at once.
type resetJournal struct {
	*groupKeyDevices
	account     chatdb.E2EEAccount
	devices     []chatdb.E2EEDevice
	revocations []chatdb.E2EERevocation
	runs        int
}

func (j *resetJournal) RecoverAccountMutations(context.Context, string) error { return nil }
func (j *resetJournal) TakeAccountSnapshot(context.Context, string) (chatdb.E2EEAccount, error) {
	return j.account, nil
}
func (j *resetJournal) FindDevices(context.Context, []string) ([]chatdb.E2EEDevice, error) {
	return j.devices, nil
}
func (j *resetJournal) FindRevocations(context.Context, []string) ([]chatdb.E2EERevocation, error) {
	return j.revocations, nil
}
func (j *resetJournal) FindPublicAccounts(_ context.Context, users []string) ([]chatdb.E2EEAccount, error) {
	if slices.Contains(users, j.account.UserID) {
		return []chatdb.E2EEAccount{j.account}, nil
	}
	return nil, nil
}
func (j *resetJournal) RunAccountMutation(_ context.Context, _ string, m chatdb.E2EEAccountMutation) error {
	if m.Kind != chatdb.E2EEMutationReset || m.Reset == nil || !bytes.Equal(m.ExpectedSSK, j.account.SSKPublicKey) || m.ExpectedRevision != j.account.Revision {
		return errors.New("unexpected mutation")
	}
	j.runs++
	for i := range j.devices {
		if slices.Contains(m.Reset.DeviceIDs, j.devices[i].DeviceID) {
			j.devices[i].Status = chatdb.E2EEDeviceRevoked
		}
	}
	j.account.PreviousSSKs = append(j.account.PreviousSSKs, chatdb.E2EEPreviousSSK{Public: j.account.SSKPublicKey, Until: m.Reset.At})
	j.account.SSKPublicKey = m.Reset.SSKPublicKey
	j.account.Revision++
	j.account.CompletedMutations = append(j.account.CompletedMutations, m.ID)
	return nil
}

// resetCodes holds one credential and the last code sent to it.
type resetCodes struct {
	database.ChatDatabaseInterface
	credential chatdb.Credential
	code       chatdb.VerifyCode
	consumed   string
	attempts   int
}

// The real lookups report a missing record as mongo.ErrNoDocuments, not as nil.
func (c *resetCodes) TakeCredentialByAccount(_ context.Context, account string) (*chatdb.Credential, error) {
	if account != c.credential.Account {
		return nil, errs.Wrap(mongo.ErrNoDocuments)
	}
	credential := c.credential
	return &credential, nil
}
func (c *resetCodes) TakeLastVerifyCode(_ context.Context, account string) (*chatdb.VerifyCode, error) {
	if account != c.code.Account {
		return nil, errs.Wrap(mongo.ErrNoDocuments)
	}
	code := c.code
	return &code, nil
}
func (c *resetCodes) TryIncrementVerifyCodeAttempt(_ context.Context, _ string, limit int) (bool, error) {
	if c.code.Count >= limit {
		return false, nil
	}
	c.attempts++
	c.code.Count++
	return true, nil
}
func (c *resetCodes) ConsumeVerifyCodeForOperation(_ context.Context, _, account, code, operation string, _ int, _ time.Time) (bool, error) {
	if account != c.code.Account || code != c.code.Code || (c.consumed != "" && c.consumed != operation) {
		return false, nil
	}
	c.consumed = operation
	c.code.Used, c.code.ConsumedOperation = true, operation
	return true, nil
}

func resetRequest(t *testing.T, version int64) *chatpb.E2EEAccountResetReq {
	t.Helper()
	_, ssk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	aek, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public := aek.PublicKey().Bytes()
	return &chatpb.E2EEAccountResetReq{DeviceID: "d-alice-new", SskPublic: ssk.Public().(ed25519.PublicKey),
		Aek:    &chatpb.E2EEAEK{Version: version, Public: public, Signature: ed25519.Sign(ssk, e2eeAEKStatement("alice", version, public))},
		Sealed: bytes.Repeat([]byte{9}, 64), Email: "alice@example.test", VerifyCode: "246810"}
}

func TestAccountResetReplacesLostKeysAfterTheOwnEmailCode(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob")
	// Only the reset may send roster notices here, not bob's enrolment racing the first key.
	w.noJoined = true
	w.enroll("alice")
	w.enroll("bob")
	if err := w.put("alice", 1, "create", randomKey(t), "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	oldSSK := w.ssk["alice"].Public().(ed25519.PublicKey)
	journal := &resetJournal{groupKeyDevices: w.devices,
		account: chatdb.E2EEAccount{UserID: "alice", SSKPublicKey: oldSSK, Revision: 3},
		devices: []chatdb.E2EEDevice{
			{UserID: "alice", DeviceID: "d-alice", Status: chatdb.E2EEDeviceActive},
			{UserID: "alice", DeviceID: "d-alice-old", Status: chatdb.E2EEDeviceRevoked},
		},
		revocations: []chatdb.E2EERevocation{{UserID: "alice", DeviceID: "d-alice-old", Signature: bytes.Repeat([]byte{1}, 64), CreatedAt: time.Now().Add(-time.Hour)}},
	}
	codes := &resetCodes{credential: chatdb.Credential{UserID: "alice", Account: "alice@example.test", Type: constant.CredentialEmail},
		code: chatdb.VerifyCode{ID: "code-1", Account: "alice@example.test", Code: "246810", UsedFor: constant.VerificationCodeForEncryptionReset, Duration: 300, CreateTime: time.Now()}}
	w.srv.e2ee, w.srv.Database = journal, codes
	ctx := userContext("alice")
	request := resetRequest(t, 2)

	if _, err := w.srv.E2EEAccountReset(ctx, request); !errors.Is(err, errs.ErrNoPermission) {
		t.Fatal("reset accepted without delivered email verification", err)
	}
	w.srv.conf.Mail.Use = constant.VerifyMail
	wrong := proto.Clone(request).(*chatpb.E2EEAccountResetReq)
	wrong.VerifyCode = "135790"
	if _, err := w.srv.E2EEAccountReset(ctx, wrong); !errors.Is(err, eerrs.ErrVerifyCodeNotMatch) || codes.attempts != 1 {
		t.Fatal("wrong code", err)
	}
	if _, err := w.srv.E2EEAccountReset(userContext("bob"), request); err == nil {
		t.Fatal("another account used alice's email")
	}
	unknown := proto.Clone(request).(*chatpb.E2EEAccountResetReq)
	unknown.Email = "nobody@example.test"
	if _, err := w.srv.E2EEAccountReset(ctx, unknown); !errors.Is(err, errs.ErrNoPermission) {
		t.Fatal("unregistered email", err)
	}
	// The code must have been requested for an encryption reset, and still be valid.
	for _, c := range []struct {
		name string
		edit func(*chatdb.VerifyCode)
		want error
	}{
		{"password code", func(v *chatdb.VerifyCode) { v.UsedFor = constant.VerificationCodeForResetPassword }, eerrs.ErrVerifyCodeNotMatch},
		{"expired", func(v *chatdb.VerifyCode) { v.CreateTime = time.Now().Add(-time.Hour) }, eerrs.ErrVerifyCodeExpired},
		{"too many attempts", func(v *chatdb.VerifyCode) { v.Count = 5 }, eerrs.ErrVerifyCodeMaxCount},
		{"never sent", func(v *chatdb.VerifyCode) { v.Account = "other@example.test" }, eerrs.ErrVerifyCodeExpired},
	} {
		saved := codes.code
		c.edit(&codes.code)
		if _, err := w.srv.E2EEAccountReset(ctx, request); !errors.Is(err, c.want) {
			t.Fatal(c.name, err)
		}
		codes.code = saved
	}
	skipped := resetRequest(t, 3)
	skipped.VerifyCode = request.VerifyCode
	if _, err := w.srv.E2EEAccountReset(ctx, skipped); !errors.Is(err, eerrs.ErrKeyVersionStale) {
		t.Fatal("reset skipped an AEK version", err)
	}
	if journal.runs != 0 || codes.consumed != "" {
		t.Fatal("a refused reset changed the account")
	}

	if _, err := w.srv.E2EEAccountReset(ctx, request); err != nil {
		t.Fatal(err)
	}
	stored, _ := w.store.AccountKey(ctx, "alice")
	if !bytes.Equal(stored.SSKPublic, request.SskPublic) || len(stored.AEKs) != 1 || stored.Current().Version != 2 || !bytes.Equal(stored.Sealed, request.Sealed) {
		t.Fatal("account key not replaced")
	}
	if journal.runs != 1 || journal.devices[0].Status != chatdb.E2EEDeviceRevoked || !bytes.Equal(journal.account.SSKPublicKey, request.SskPublic) {
		t.Fatal("devices not revoked by the reset")
	}
	// The same request resumes; another one with the same code does not.
	if _, err := w.srv.E2EEAccountReset(ctx, request); err != nil || journal.runs != 1 {
		t.Fatal("retry", err)
	}
	other := resetRequest(t, 3)
	other.VerifyCode = request.VerifyCode
	if _, err := w.srv.E2EEAccountReset(ctx, other); !errors.Is(err, eerrs.ErrVerifyCodeUsed) {
		t.Fatal("one code reset the account twice", err)
	}

	// Bob's copy for alice no longer counts, so the next send re-keys and shares with alice.
	state := w.state("bob")
	if !slices.Contains(state.Missing, "alice") || !state.Rekey {
		t.Fatalf("state after reset: missing=%v rekey=%v", state.Missing, state.Rekey)
	}

	// The directory keeps the replaced signing key and hides the unsigned reset revocations.
	entry, err := w.srv.readE2EEPublicDirectory(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(entry.PreviousSsks) != 1 || !bytes.Equal(entry.PreviousSsks[0].SskPub, oldSSK) || entry.PreviousSsks[0].Until == 0 {
		t.Fatal("previous signing key missing")
	}
	if len(entry.Revocations) != 1 || entry.Revocations[0].DeviceID != "d-alice-old" {
		t.Fatal("unsigned revocation listed")
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		w.mu.Lock()
		var devices, roster bool
		for _, notice := range w.notices {
			devices = devices || (notice.Key == "xim.e2ee.devices" && notice.RecvUserID == "alice")
			roster = roster || (notice.Key == "xim.e2ee.roster" && notice.RecvUserID == "bob" && notice.Data == `{"conversationID":"sg_team"}`)
			if notice.Key == "xim.e2ee.roster" && notice.RecvUserID == "alice" {
				t.Error("the reset account got its own roster notice")
			}
		}
		w.mu.Unlock()
		if devices && roster {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("notices: devices=%v roster=%v", devices, roster)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAccountResetTakesTheSuperCodeOnlyOutsideProduction(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob")
	w.noJoined = true
	w.enroll("alice")
	w.enroll("bob")
	oldSSK := w.ssk["alice"].Public().(ed25519.PublicKey)
	journal := &resetJournal{groupKeyDevices: w.devices,
		account: chatdb.E2EEAccount{UserID: "alice", SSKPublicKey: oldSSK, Revision: 3},
		devices: []chatdb.E2EEDevice{{UserID: "alice", DeviceID: "d-alice", Status: chatdb.E2EEDeviceActive}},
	}
	// No code was sent: the super code mode sends none.
	codes := &resetCodes{credential: chatdb.Credential{UserID: "alice", Account: "alice@example.test", Type: constant.CredentialEmail}}
	w.srv.e2ee, w.srv.Database = journal, codes
	w.srv.conf.Mail.Use = constant.VerifySuperCode
	w.srv.Code.SuperCode = "888888"
	ctx := userContext("alice")
	request := resetRequest(t, 2)
	request.VerifyCode = "888888"

	if _, err := w.srv.E2EEAccountReset(ctx, request); !errors.Is(err, errs.ErrNoPermission) {
		t.Fatal("production took the super code", err)
	}
	w.srv.superCodeResets = true
	wrong := proto.Clone(request).(*chatpb.E2EEAccountResetReq)
	wrong.VerifyCode = "123456"
	if _, err := w.srv.E2EEAccountReset(ctx, wrong); !errors.Is(err, eerrs.ErrVerifyCodeNotMatch) {
		t.Fatal("wrong super code", err)
	}
	other := proto.Clone(request).(*chatpb.E2EEAccountResetReq)
	other.Email = "nobody@example.test"
	if _, err := w.srv.E2EEAccountReset(ctx, other); !errors.Is(err, errs.ErrNoPermission) {
		t.Fatal("the super code reset with an email not the account's", err)
	}
	if journal.runs != 0 {
		t.Fatal("a refused reset changed the account")
	}
	if _, err := w.srv.E2EEAccountReset(ctx, request); err != nil {
		t.Fatal(err)
	}
	stored, _ := w.store.AccountKey(ctx, "alice")
	if !bytes.Equal(stored.SSKPublic, request.SskPublic) || journal.runs != 1 || codes.consumed != "" {
		t.Fatal("account not reset by the super code")
	}
}

func TestProductionEnv(t *testing.T) {
	for env, want := range map[string]bool{"": true, "test": false, " TEST ": false, "dev": false, "local": false, "staging": false, "prod": true, " PROD ": true, "production": true, "tset": true} {
		t.Setenv("DEPLOY_ENV", env)
		if productionEnv() != want {
			t.Fatal(env)
		}
	}
}

func TestSuperCodeModeOnlyStartsInTestDeployments(t *testing.T) {
	if err := checkSuperCodeAllowed(true, constant.VerifySuperCode, ""); err == nil {
		t.Fatal("production started with a phone super code")
	}
	if err := checkSuperCodeAllowed(true, "", constant.VerifySuperCode); err == nil {
		t.Fatal("production started with a mail super code")
	}
	if err := checkSuperCodeAllowed(true, "ali", constant.VerifyMail); err != nil {
		t.Fatalf("production with real codes: %v", err)
	}
	if err := checkSuperCodeAllowed(false, constant.VerifySuperCode, constant.VerifySuperCode); err != nil {
		t.Fatalf("test deployment with super codes: %v", err)
	}
}

func TestResetCodeIsRefusedAtOnceWhereTheSuperCodeCannotReset(t *testing.T) {
	srv := &chatSvr{}
	srv.conf.Mail.Use = constant.VerifySuperCode
	req := &chatpb.SendVerifyCodeReq{UsedFor: constant.VerificationCodeForEncryptionReset, Email: "alice@example.test"}
	if _, err := srv.SendVerifyCode(context.Background(), req); !errors.Is(err, errs.ErrNoPermission) {
		t.Fatal("production sent a reset code it would not take", err)
	}
}
