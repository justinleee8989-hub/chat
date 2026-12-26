package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openimsdk/tools/errs"

	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/common/db/database"
	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
	"github.com/openimsdk/chat/pkg/eerrs"
	adminpb "github.com/openimsdk/chat/pkg/protocol/admin"
)

type countingLimiter struct {
	policy cache.LoginPolicy
	fails  map[string]int64
	locked map[string]bool
}

func (c *countingLimiter) Locked(_ context.Context, account, _ string) (time.Duration, error) {
	if c.locked[account] {
		return time.Minute, nil
	}
	return 0, nil
}

func (c *countingLimiter) Fail(_ context.Context, account, _ string) (time.Duration, error) {
	c.fails[account]++
	lock := c.policy.LockFor(c.fails[account])
	if lock > 0 {
		c.locked[account] = true
	}
	return lock, nil
}

func (c *countingLimiter) Succeed(_ context.Context, account string) error {
	delete(c.fails, account)
	return nil
}

type adminLoginDatabase struct {
	database.AdminDatabaseInterface
}

func (adminLoginDatabase) GetAdmin(context.Context, string) (*admindb.Admin, error) {
	return &admindb.Admin{Account: "root", UserID: "im-admin", Password: "right"}, nil
}

func TestAdminLoginLocksAfterRepeatedWrongPasswords(t *testing.T) {
	account, _ := cache.LoginPolicies(0, 0, 0, 0, 0)
	limiter := &countingLimiter{policy: account, fails: map[string]int64{}, locked: map[string]bool{}}
	srv := &adminServer{Database: adminLoginDatabase{}, loginLimit: limiter}
	var err error
	for i := 0; i < account.MaxFails; i++ {
		_, err = srv.Login(context.Background(), &adminpb.LoginReq{Account: "root", Password: "wrong"})
	}
	var code errs.CodeError
	if !errors.As(err, &code) || code.Code() != eerrs.ErrLoginLocked.Code() {
		t.Fatalf("after %d wrong passwords: %v; want LoginLocked", account.MaxFails, err)
	}
	if limiter.fails["root"] != int64(account.MaxFails) {
		t.Fatalf("failures counted under %v; want the admin account name", limiter.fails)
	}
	_, err = srv.Login(context.Background(), &adminpb.LoginReq{Account: "root", Password: "right"})
	if !errors.As(err, &code) || code.Code() != eerrs.ErrLoginLocked.Code() {
		t.Fatalf("right password while locked: %v", err)
	}
}
