package admin

import (
	"context"
	"errors"
	"testing"

	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/mongo"

	"github.com/openimsdk/chat/pkg/common/db/database"
	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
	"github.com/openimsdk/chat/pkg/common/loginlimit"
	"github.com/openimsdk/chat/pkg/common/loginlimit/loginlimittest"
	"github.com/openimsdk/chat/pkg/common/password"
	"github.com/openimsdk/chat/pkg/eerrs"
	adminpb "github.com/openimsdk/chat/pkg/protocol/admin"
)

// The database keeps passwords only as password.Hash.
var rightHash, _ = password.Hash("right")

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
	limiter := loginlimittest.NewMemoryLimiter()
	srv := &adminServer{Database: adminLoginDatabase{}, loginLimit: loginlimit.NewGuard(limiter)}
	var err error
	for i := 0; i < limiter.Account.MaxFails; i++ {
		_, err = srv.Login(context.Background(), &adminpb.LoginReq{Account: "root", Password: "wrong", Ip: "10.0.0.1"})
	}
	if !lockedCode(err) {
		t.Fatalf("after %d wrong passwords: %v; want LoginLocked", limiter.Account.MaxFails, err)
	}
	if got := limiter.AccountFails("root"); got != int64(limiter.Account.MaxFails) {
		t.Fatalf("%d failures counted for the admin account name; want %d", got, limiter.Account.MaxFails)
	}
	// Locked: even the right password, from another address, is refused.
	_, err = srv.Login(context.Background(), &adminpb.LoginReq{Account: "root", Password: "right", Ip: "10.0.0.2"})
	if !lockedCode(err) {
		t.Fatalf("right password while locked: %v", err)
	}
}

func TestAdminLoginLocksIPGuessingAccounts(t *testing.T) {
	limiter := loginlimittest.NewMemoryLimiter()
	srv := &adminServer{Database: adminLoginDatabase{}, loginLimit: loginlimit.NewGuard(limiter)}
	var err error
	for i := 0; i < limiter.IP.MaxFails; i++ {
		_, err = srv.Login(context.Background(), &adminpb.LoginReq{Account: "nobody", Password: "guess", Ip: "10.9.9.9"})
	}
	if !lockedCode(err) {
		t.Fatalf("after %d unknown-account tries: %v; want LoginLocked", limiter.IP.MaxFails, err)
	}
	if _, err := srv.Login(context.Background(), &adminpb.LoginReq{Account: "root", Password: "right", Ip: "10.9.9.9"}); !lockedCode(err) {
		t.Fatalf("locked IP signed in: %v", err)
	}
}
