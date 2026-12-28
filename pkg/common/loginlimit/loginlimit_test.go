package loginlimit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openimsdk/tools/errs"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/common/loginlimit"
	"github.com/openimsdk/chat/pkg/common/loginlimit/loginlimittest"
	"github.com/openimsdk/chat/pkg/eerrs"
)

func TestPoliciesDefaultsAndOverrides(t *testing.T) {
	account, ip := loginlimit.Policies(config.LoginLimit{})
	if account != cache.DefaultAccountLoginPolicy || ip != cache.DefaultIPLoginPolicy {
		t.Fatalf("defaults: %+v %+v", account, ip)
	}
	if ip.MaxFails <= account.MaxFails {
		t.Fatal("the IP limit should be looser than the account limit")
	}
	account, _ = loginlimit.Policies(config.LoginLimit{AccountMaxFails: 3, BaseLockSeconds: 10, MaxLockSeconds: 5})
	if account.MaxFails != 3 || account.BaseLock != 10*time.Second || account.MaxLock != 10*time.Second {
		t.Fatalf("overrides: %+v", account)
	}
}

// The app reads errDlt of LoginLocked as a bare number of seconds.
func TestLockedErrorCarriesTheSecondsAlone(t *testing.T) {
	limiter := loginlimittest.NewMemoryLimiter()
	wrong := eerrs.ErrPassword.Wrap()
	var err error
	for i := 0; i < limiter.Account.MaxFails; i++ {
		err = loginlimit.Failed(context.Background(), limiter, "a", "", wrong)
	}
	var code errs.CodeError
	if !errors.As(err, &code) || code.Code() != eerrs.ErrLoginLocked.Code() {
		t.Fatalf("after %d failures: %v; want LoginLocked", limiter.Account.MaxFails, err)
	}
	if got := code.Detail(); got != "60" {
		t.Fatalf("errDlt %q; want the seconds alone", got)
	}
	if err := loginlimit.Locked(context.Background(), limiter, "a", ""); !errors.As(err, &code) || code.Detail() != "60" {
		t.Fatalf("Locked: %v", err)
	}
	limiter.Advance(time.Minute)
	if err := loginlimit.Locked(context.Background(), limiter, "a", ""); err != nil {
		t.Fatalf("after the lock: %v", err)
	}
}
