package chat

import (
	"context"
	"errors"
	"github.com/openimsdk/chat/pkg/common/password"
	"testing"
	"time"

	constantpb "github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/mongo"
	"google.golang.org/grpc"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/common/db/database"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	adminpb "github.com/openimsdk/chat/pkg/protocol/admin"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	chatClient "github.com/openimsdk/chat/pkg/rpclient/chat"
)

// The database keeps passwords only as password.Hash.
var rightHash, _ = password.Hash("right")

// memoryLoginLimiter applies a cache.LoginPolicy in memory, the way the Redis one does.
type memoryLoginLimiter struct {
	account, ip cache.LoginPolicy
	fails       map[string]int64
	lockedUntil map[string]time.Time
	now         time.Time
}

func newMemoryLoginLimiter() *memoryLoginLimiter {
	account, ip := cache.LoginPolicies(config.LoginLimit{})
	return &memoryLoginLimiter{account: account, ip: ip, fails: map[string]int64{}, lockedUntil: map[string]time.Time{}, now: time.Unix(1000, 0)}
}

func (m *memoryLoginLimiter) keys(account, ip string) map[string]cache.LoginPolicy {
	keys := map[string]cache.LoginPolicy{}
	if account != "" {
		keys["a:"+account] = m.account
	}
	if ip != "" {
		keys["i:"+ip] = m.ip
	}
	return keys
}

func (m *memoryLoginLimiter) Locked(_ context.Context, account, ip string) (time.Duration, error) {
	var longest time.Duration
	for key := range m.keys(account, ip) {
		if wait := m.lockedUntil[key].Sub(m.now); wait > longest {
			longest = wait
		}
	}
	return longest, nil
}

func (m *memoryLoginLimiter) Fail(_ context.Context, account, ip string) (time.Duration, error) {
	var longest time.Duration
	for key, policy := range m.keys(account, ip) {
		m.fails[key]++
		if lock := policy.LockFor(m.fails[key]); lock > 0 {
			m.lockedUntil[key] = m.now.Add(lock)
			if lock > longest {
				longest = lock
			}
		}
	}
	return longest, nil
}

func (m *memoryLoginLimiter) Succeed(_ context.Context, account string) error {
	delete(m.fails, "a:"+account)
	delete(m.lockedUntil, "a:"+account)
	return nil
}

type loginDatabase struct {
	database.ChatDatabaseInterface
	passwordReads int
}

func (d *loginDatabase) TakeCredentialByAccount(_ context.Context, account string) (*chatdb.Credential, error) {
	if account != "alice" {
		return nil, mongo.ErrNoDocuments
	}
	return &chatdb.Credential{UserID: "u-alice", Account: "alice", Type: constant.CredentialAccount}, nil
}

func (d *loginDatabase) TakeAccount(context.Context, string) (*chatdb.Account, error) {
	d.passwordReads++
	return &chatdb.Account{UserID: "u-alice", Password: rightHash}, nil
}

func (d *loginDatabase) TakeAttributeByUserID(context.Context, string) (*chatdb.Attribute, error) {
	return &chatdb.Attribute{UserID: "u-alice"}, nil
}

func (d *loginDatabase) LoginRecord(context.Context, *chatdb.UserLoginRecord, *string) error {
	return nil
}

type loginAdmin struct {
	adminpb.AdminClient
	created []*adminpb.CreateTokenReq
}

func (*loginAdmin) CheckLoginForbidden(context.Context, *adminpb.CheckLoginForbiddenReq, ...grpc.CallOption) (*adminpb.CheckLoginForbiddenResp, error) {
	return &adminpb.CheckLoginForbiddenResp{}, nil
}

func (a *loginAdmin) CreateToken(_ context.Context, req *adminpb.CreateTokenReq, _ ...grpc.CallOption) (*adminpb.CreateTokenResp, error) {
	a.created = append(a.created, req)
	return &adminpb.CreateTokenResp{Token: "t"}, nil
}

func loginService() (*chatSvr, *loginDatabase, *memoryLoginLimiter) {
	db := &loginDatabase{}
	limiter := newMemoryLoginLimiter()
	return &chatSvr{Database: db, Admin: chatClient.NewAdminClient(&loginAdmin{}), loginLimit: limiter, e2ee: &sessionStore{}}, db, limiter
}

func TestLoginOfAnEncryptedAccountCreatesItsTokenPending(t *testing.T) {
	s, _, _ := loginService()
	admin := &loginAdmin{}
	s.Admin = chatClient.NewAdminClient(admin)
	s.e2ee = &sessionStore{account: chatdb.E2EEAccount{UserID: "u-alice"}}
	resp, err := s.Login(context.Background(), &chatpb.LoginReq{Account: "alice", Password: "right"})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.ApprovalRequired || len(admin.created) != 1 || admin.created[0].State != constant.PendingChatToken {
		t.Fatalf("approval=%v created=%v; want one token created pending", resp.ApprovalRequired, admin.created)
	}
	s.e2ee = &sessionStore{}
	resp, err = s.Login(context.Background(), &chatpb.LoginReq{Account: "alice", Password: "right"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.ApprovalRequired || admin.created[1].State != constantpb.NormalToken {
		t.Fatalf("account without encryption: approval=%v state=%d", resp.ApprovalRequired, admin.created[1].State)
	}
}

func codeOf(err error) int {
	var code errs.CodeError
	if errors.As(err, &code) {
		return code.Code()
	}
	return 0
}

func login(s *chatSvr, account, password, ip string) error {
	_, err := s.Login(context.Background(), &chatpb.LoginReq{Account: account, Password: password, Ip: ip})
	return err
}

func TestLoginLocksAccountAfterRepeatedWrongPasswords(t *testing.T) {
	s, db, limiter := loginService()
	for i := 1; i < cache.DefaultAccountLoginPolicy.MaxFails; i++ {
		if err := login(s, "alice", "wrong", "10.0.0.1"); codeOf(err) != eerrs.ErrPassword.Code() {
			t.Fatalf("failure %d: %v; want PasswordError", i, err)
		}
	}
	if err := login(s, "alice", "wrong", "10.0.0.2"); codeOf(err) != eerrs.ErrLoginLocked.Code() {
		t.Fatalf("5th failure: %v; want LoginLocked", err)
	}
	reads := db.passwordReads
	// Locked: even the right password, from another address, is refused without a check.
	if err := login(s, "alice", "right", "10.0.0.3"); codeOf(err) != eerrs.ErrLoginLocked.Code() {
		t.Fatalf("right password while locked: %v; want LoginLocked", err)
	}
	if db.passwordReads != reads {
		t.Fatal("password was compared while the account was locked")
	}
	// After the lock, the right password works and clears the count.
	limiter.now = limiter.now.Add(cache.DefaultAccountLoginPolicy.BaseLock + time.Second)
	if err := login(s, "alice", "right", "10.0.0.3"); err != nil {
		t.Fatalf("right password after the lock: %v", err)
	}
	if limiter.fails["a:u-alice"] != 0 {
		t.Fatal("success did not clear the account's failures")
	}
}

func TestLoginLockEscalates(t *testing.T) {
	s, _, limiter := loginService()
	policy := cache.DefaultAccountLoginPolicy
	for i := 0; i < policy.MaxFails; i++ {
		_ = login(s, "alice", "wrong", "")
	}
	first := limiter.lockedUntil["a:u-alice"].Sub(limiter.now)
	limiter.now = limiter.now.Add(first)
	_ = login(s, "alice", "wrong", "")
	second := limiter.lockedUntil["a:u-alice"].Sub(limiter.now)
	if first != policy.BaseLock || second != 2*policy.BaseLock {
		t.Fatalf("locks %v then %v; want %v then %v", first, second, policy.BaseLock, 2*policy.BaseLock)
	}
}

func TestLoginLocksIPGuessingManyAccounts(t *testing.T) {
	s, _, _ := loginService()
	policy := cache.DefaultIPLoginPolicy
	var err error
	for i := 0; i < policy.MaxFails; i++ {
		err = login(s, "nobody", "guess", "10.9.9.9")
	}
	if codeOf(err) != eerrs.ErrLoginLocked.Code() {
		t.Fatalf("after %d unknown-account tries: %v; want LoginLocked", policy.MaxFails, err)
	}
	if err := login(s, "alice", "right", "10.9.9.9"); codeOf(err) != eerrs.ErrLoginLocked.Code() {
		t.Fatalf("locked IP signed in: %v", err)
	}
	if err := login(s, "alice", "right", "10.9.9.8"); err != nil {
		t.Fatalf("other IP refused: %v", err)
	}
}

func TestChangePasswordCountsWrongCurrentPassword(t *testing.T) {
	s, _, limiter := loginService()
	s.Database = &changePasswordDatabase{loginDatabase: &loginDatabase{}}
	ctx := context.WithValue(context.Background(), constant.RpcOpUserID, "u-alice")
	ctx = context.WithValue(ctx, constant.RpcOpUserType, []string{"1"})
	var err error
	for i := 0; i < cache.DefaultAccountLoginPolicy.MaxFails; i++ {
		_, err = s.ChangePassword(ctx, &chatpb.ChangePasswordReq{UserID: "u-alice", CurrentPassword: "wrong", NewPassword: "new"})
	}
	if codeOf(err) != eerrs.ErrLoginLocked.Code() || limiter.fails["a:u-alice"] == 0 {
		t.Fatalf("wrong current passwords: %v; want LoginLocked", err)
	}
}

type changePasswordDatabase struct{ *loginDatabase }

func (d *changePasswordDatabase) GetUser(context.Context, string) (*chatdb.Account, error) {
	return &chatdb.Account{UserID: "u-alice", Password: rightHash}, nil
}
