package chat

import (
	"context"
	"strconv"
	"time"

	"github.com/openimsdk/tools/log"

	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/eerrs"
)

// Password sign-in is limited per account and per IP (cache.LoginLimiter). The account is
// counted by user ID, so its account name, phone number and email share one count.

// loginLocked refuses before any password is compared while the account or IP is locked.
// A nil limiter (unit tests only; Start always sets one) does not limit.
func loginLocked(ctx context.Context, limiter cache.LoginLimiter, account, ip string) error {
	if limiter == nil {
		return nil
	}
	wait, err := limiter.Locked(ctx, account, ip)
	if err != nil {
		return err
	}
	if wait > 0 {
		return lockedError(wait)
	}
	return nil
}

// loginFailed counts a wrong password and returns wrong, or the lock it started.
func loginFailed(ctx context.Context, limiter cache.LoginLimiter, account, ip string, wrong error) error {
	if limiter == nil {
		return wrong
	}
	wait, err := limiter.Fail(ctx, account, ip)
	if err != nil {
		return err
	}
	if wait > 0 {
		log.ZWarn(ctx, "password sign-in locked after repeated failures", nil, "account", account, "ip", ip, "lock", wait)
		return lockedError(wait)
	}
	return wrong
}

// loginSucceeded clears the account's failures; a failure to clear them is only logged.
func loginSucceeded(ctx context.Context, limiter cache.LoginLimiter, account string) {
	if limiter == nil {
		return
	}
	if err := limiter.Succeed(ctx, account); err != nil {
		log.ZWarn(ctx, "clear password failures", err, "account", account)
	}
}

// lockedError is ErrLoginLocked with the whole seconds to wait as errDlt.
func lockedError(wait time.Duration) error {
	seconds := int64((wait + time.Second - 1) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return eerrs.ErrLoginLocked.WrapMsg(strconv.FormatInt(seconds, 10))
}
