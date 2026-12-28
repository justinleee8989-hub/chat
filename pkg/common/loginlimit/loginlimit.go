// Package loginlimit is how admin-rpc and chat-rpc use cache.LoginLimiter around a password
// comparison: the policies from the configuration, and the errors and logs the client sees.
// Each service builds one Guard at startup (New).
package loginlimit

import (
	"context"
	"strconv"
	"time"

	"github.com/openimsdk/tools/log"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/eerrs"
)

// Policies builds the account and IP policies from the configuration; zeros take the defaults
// (cache.DefaultAccountLoginPolicy, cache.DefaultIPLoginPolicy).
func Policies(c config.LoginLimit) (account, ip cache.LoginPolicy) {
	shared := cache.LoginPolicy{
		BaseLock: time.Duration(c.BaseLockSeconds) * time.Second,
		MaxLock:  time.Duration(c.MaxLockSeconds) * time.Second,
		Window:   time.Duration(c.WindowSeconds) * time.Second,
	}
	account, ip = shared, shared
	account.MaxFails, ip.MaxFails = c.AccountMaxFails, c.IPMaxFails
	return account.WithDefaults(cache.DefaultAccountLoginPolicy), ip.WithDefaults(cache.DefaultIPLoginPolicy)
}

// Guard is the sign-in limit of one service. Sign-in uses Locked, Failed and Succeeded around a
// password comparison. account is what the limit counts per account (a user ID, an admin account
// name) and may be empty when the account is unknown or only the IP is checked; ip may be empty
// when there is no client address (a password change) or only the account is checked.
type Guard struct {
	limiter cache.LoginLimiter
}

// New is the Guard of a service: failures counted under scope ("user", "admin") in the shared
// Redis, with the policies of the configuration.
func New(rdb *cache.SharedRedis, scope string, c config.LoginLimit) Guard {
	account, ip := Policies(c)
	return NewGuard(cache.NewLoginLimiter(rdb, scope, account, ip))
}

// NewGuard is a Guard over limiter (tests: loginlimittest.MemoryLimiter).
func NewGuard(limiter cache.LoginLimiter) Guard {
	return Guard{limiter: limiter}
}

// Locked refuses before any password is compared while the account or IP is locked, so guessing
// during a lock learns nothing, not even with the right password.
func (g Guard) Locked(ctx context.Context, account, ip string) error {
	wait, err := g.limiter.Locked(ctx, account, ip)
	if err != nil {
		return err
	}
	if wait > 0 {
		return lockedError(wait)
	}
	return nil
}

// Failed counts a wrong password (or an unknown account) and returns wrong, or the lock it
// started.
func (g Guard) Failed(ctx context.Context, account, ip string, wrong error) error {
	wait, err := g.limiter.Fail(ctx, account, ip)
	if err != nil {
		return err
	}
	if wait > 0 {
		log.ZWarn(ctx, "password sign-in locked after repeated failures", nil, "account", account, "ip", ip, "lock", wait)
		return lockedError(wait)
	}
	return wrong
}

// Succeeded clears the account's failures; a failure to clear them is only logged.
func (g Guard) Succeeded(ctx context.Context, account string) {
	if err := g.limiter.Succeed(ctx, account); err != nil {
		log.ZWarn(ctx, "clear password failures", err, "account", account)
	}
}

// lockedError is ErrLoginLocked whose errDlt is only the whole seconds to wait, as a bare number
// ("125"): the app reads it as Number(errDlt) to say how many minutes are left
// (example/features/im/shared/error-message.ts, code 20222). Do not add words or key-values to it.
func lockedError(wait time.Duration) error {
	seconds := int64((wait + time.Second - 1) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return eerrs.ErrLoginLocked.WrapMsg(strconv.FormatInt(seconds, 10))
}
