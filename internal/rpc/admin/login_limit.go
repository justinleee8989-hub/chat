package admin

import (
	"context"
	"strconv"
	"time"

	"github.com/openimsdk/tools/log"

	"github.com/openimsdk/chat/pkg/eerrs"
)

// Admin sign-in is limited per admin account, like user sign-in (cache.LoginLimiter). A nil
// limiter (unit tests only; Start always sets one) does not limit.

func (o *adminServer) loginLocked(ctx context.Context, account string) error {
	if o.loginLimit == nil {
		return nil
	}
	wait, err := o.loginLimit.Locked(ctx, account, "")
	if err != nil {
		return err
	}
	if wait > 0 {
		return lockedError(wait)
	}
	return nil
}

func (o *adminServer) loginFailed(ctx context.Context, account string) error {
	wrong := eerrs.ErrPassword.Wrap()
	if o.loginLimit == nil {
		return wrong
	}
	wait, err := o.loginLimit.Fail(ctx, account, "")
	if err != nil {
		return err
	}
	if wait > 0 {
		log.ZWarn(ctx, "admin sign-in locked after repeated failures", nil, "account", account, "lock", wait)
		return lockedError(wait)
	}
	return wrong
}

func (o *adminServer) loginSucceeded(ctx context.Context, account string) {
	if o.loginLimit == nil {
		return
	}
	if err := o.loginLimit.Succeed(ctx, account); err != nil {
		log.ZWarn(ctx, "clear admin password failures", err, "account", account)
	}
}

func lockedError(wait time.Duration) error {
	seconds := int64((wait + time.Second - 1) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return eerrs.ErrLoginLocked.WrapMsg(strconv.FormatInt(seconds, 10))
}
