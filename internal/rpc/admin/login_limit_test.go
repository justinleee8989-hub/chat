package admin

import (
	"context"
	"errors"
	"github.com/openimsdk/chat/pkg/common/password"
	"testing"
	"time"

	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/mongo"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/common/db/database"
	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
	"github.com/openimsdk/chat/pkg/eerrs"
	adminpb "github.com/openimsdk/chat/pkg/protocol/admin"
)

// The database keeps passwords only as password.Hash.
var rightHash, _ = password.Hash("right")

// countingLimiter applies a cache.LoginPolicy per account and per IP in memory.
type countingLimiter struct {
	account, ip cache.LoginPolicy
	fails       map[string]int64
	locked      map[string]bool
}

func newCountingLimiter() *countingLimiter {
	account, ip := cache.LoginPolicies(config.LoginLimit{})
	return &countingLimiter{account: account, ip: ip, fails: map[string]int64{}, locked: map[string]bool{}}
}

func (c *countingLimiter) keys(account, ip string) map[string]cache.LoginPolicy {
	keys := map[string]cache.LoginPolicy{}
	if account != "" {
		keys["a:"+account] = c.account
	}
	if ip != "" {
		keys["i:"+ip] = c.ip
	}
	return keys
}

func (c *countingLimiter) Locked(_ context.Context, account, ip string) (time.Duration, error) {
	for key := range c.keys(account, ip) {
		if c.locked[key] {
			return time.Minute, nil
		}
	}
	return 0, nil
}

func (c *countingLimiter) Fail(_ context.Context, account, ip string) (time.Duration, error) {
	var longest time.Duration
	for key, policy := range c.keys(account, ip) {
		c.fails[key]++
		if lock := policy.LockFor(c.fails[key]); lock > 0 {
			c.locked[key] = true
			longest = max(longest, lock)
		}
	}
	return longest, nil
}

func (c *countingLimiter) Succeed(_ context.Context, account string) error {
	delete(c.fails, "a:"+account)
	return nil
}

type adminLoginDatabase struct {
	database.AdminDatabaseInterface
}

func (adminLoginDatabase) GetAdmin(_ context.Context, account string) (*admindb.Admin, error) {
	if account != "root" {
		return nil, mongo.ErrNoDocuments
	}
	return &admindb.Admin{Account: "root", UserID: "im-admin", Password: rightHash}, nil
}

func lockedCode(err error) bool {
	var code errs.CodeError
	return errors.As(err, &code) && code.Code() == eerrs.ErrLoginLocked.Code()
}

func TestAdminLoginLocksAfterRepeatedWrongPasswords(t *testing.T) {
	limiter := newCountingLimiter()
	srv := &adminServer{Database: adminLoginDatabase{}, loginLimit: limiter}
	var err error
	for i := 0; i < limiter.account.MaxFails; i++ {
		_, err = srv.Login(context.Background(), &adminpb.LoginReq{Account: "root", Password: "wrong", Ip: "10.0.0.1"})
	}
	if !lockedCode(err) {
		t.Fatalf("after %d wrong passwords: %v; want LoginLocked", limiter.account.MaxFails, err)
	}
	if limiter.fails["a:root"] != int64(limiter.account.MaxFails) {
		t.Fatalf("failures counted under %v; want the admin account name", limiter.fails)
	}
	// Locked: even the right password, from another address, is refused.
	_, err = srv.Login(context.Background(), &adminpb.LoginReq{Account: "root", Password: "right", Ip: "10.0.0.2"})
	if !lockedCode(err) {
		t.Fatalf("right password while locked: %v", err)
	}
}

func TestAdminLoginLocksIPGuessingAccounts(t *testing.T) {
	limiter := newCountingLimiter()
	srv := &adminServer{Database: adminLoginDatabase{}, loginLimit: limiter}
	var err error
	for i := 0; i < limiter.ip.MaxFails; i++ {
		_, err = srv.Login(context.Background(), &adminpb.LoginReq{Account: "nobody", Password: "guess", Ip: "10.9.9.9"})
	}
	if !lockedCode(err) {
		t.Fatalf("after %d unknown-account tries: %v; want LoginLocked", limiter.ip.MaxFails, err)
	}
	if _, err := srv.Login(context.Background(), &adminpb.LoginReq{Account: "root", Password: "right", Ip: "10.9.9.9"}); !lockedCode(err) {
		t.Fatalf("locked IP signed in: %v", err)
	}
}
