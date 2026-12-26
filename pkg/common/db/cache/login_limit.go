package cache

import (
	"context"
	"strconv"
	"time"

	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/redis/go-redis/v9"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/eerrs"
)

// Password sign-in failures are counted in Redis per account and per client IP. After
// MaxFails failures in a row the account (or IP) is locked for BaseLock; every further
// failure after that doubles the lock, up to MaxLock. A failure is remembered for Window
// after the last one. A successful sign-in clears the account's count, not the IP's, so one
// working account cannot be used to keep guessing others from the same address.

// LoginPolicy is how many failures lock, and for how long.
type LoginPolicy struct {
	MaxFails int
	BaseLock time.Duration
	MaxLock  time.Duration
	Window   time.Duration
}

// Default policies, used for any value the configuration leaves at zero. They are the only
// place the defaults are written: config.LoginLimit and the config files refer here.
var (
	DefaultAccountLoginPolicy = LoginPolicy{MaxFails: 5, BaseLock: time.Minute, MaxLock: time.Hour, Window: 24 * time.Hour}
	DefaultIPLoginPolicy      = LoginPolicy{MaxFails: 30, BaseLock: time.Minute, MaxLock: time.Hour, Window: 24 * time.Hour}
)

// LoginPolicies builds the account and IP policies from the configuration; zeros take the
// defaults.
func LoginPolicies(c config.LoginLimit) (account, ip LoginPolicy) {
	shared := LoginPolicy{
		BaseLock: time.Duration(c.BaseLockSeconds) * time.Second,
		MaxLock:  time.Duration(c.MaxLockSeconds) * time.Second,
		Window:   time.Duration(c.WindowSeconds) * time.Second,
	}
	account, ip = shared, shared
	account.MaxFails, ip.MaxFails = c.AccountMaxFails, c.IPMaxFails
	return account.WithDefaults(DefaultAccountLoginPolicy), ip.WithDefaults(DefaultIPLoginPolicy)
}

// WithDefaults fills the zero fields of p from d.
func (p LoginPolicy) WithDefaults(d LoginPolicy) LoginPolicy {
	if p.MaxFails <= 0 {
		p.MaxFails = d.MaxFails
	}
	if p.BaseLock <= 0 {
		p.BaseLock = d.BaseLock
	}
	if p.MaxLock <= 0 {
		p.MaxLock = d.MaxLock
	}
	if p.MaxLock < p.BaseLock {
		p.MaxLock = p.BaseLock
	}
	if p.Window <= 0 {
		p.Window = d.Window
	}
	if p.Window < p.MaxLock {
		p.Window = p.MaxLock
	}
	return p
}

// LockFor is the lock after the fails-th failure in a row: none below MaxFails, then
// BaseLock, doubling with each further failure, never above MaxLock.
func (p LoginPolicy) LockFor(fails int64) time.Duration {
	if p.MaxFails <= 0 || fails < int64(p.MaxFails) {
		return 0
	}
	lock := p.BaseLock
	for i := int64(p.MaxFails); i < fails; i++ {
		lock *= 2
		if lock >= p.MaxLock || lock <= 0 {
			return p.MaxLock
		}
	}
	if lock > p.MaxLock {
		return p.MaxLock
	}
	return lock
}

// LoginLimiter guards password checks. Every method fails closed: without Redis no
// password is compared.
type LoginLimiter interface {
	// Locked is how much longer the account or the IP stays locked; 0 when neither is.
	Locked(ctx context.Context, account, ip string) (time.Duration, error)
	// Fail counts a wrong password and returns the lock it started, 0 when none.
	Fail(ctx context.Context, account, ip string) (time.Duration, error)
	// Succeed clears the account's failures.
	Succeed(ctx context.Context, account string) error
}

type redisLoginLimiter struct {
	scope   string
	account LoginPolicy
	ip      LoginPolicy
	redis   *SharedRedis
}

// NewLoginLimiter counts failures under scope ("user", "admin") in the shared Redis.
func NewLoginLimiter(rdb *SharedRedis, scope string, account, ip LoginPolicy) LoginLimiter {
	return &redisLoginLimiter{scope: scope, account: account.WithDefaults(DefaultAccountLoginPolicy), ip: ip.WithDefaults(DefaultIPLoginPolicy), redis: rdb}
}

func (l *redisLoginLimiter) client(context.Context) (redis.UniversalClient, error) {
	if rdb := l.redis.Client(); rdb != nil {
		return rdb, nil
	}
	return nil, errs.New("login limit Redis unavailable")
}

func (l *redisLoginLimiter) failKey(kind, id string) string {
	return "CHAT_LOGIN_FAIL:" + l.scope + ":" + kind + ":" + id
}

func (l *redisLoginLimiter) lockKey(kind, id string) string {
	return "CHAT_LOGIN_LOCK:" + l.scope + ":" + kind + ":" + id
}

func (l *redisLoginLimiter) Locked(ctx context.Context, account, ip string) (time.Duration, error) {
	rdb, err := l.client(ctx)
	if err != nil {
		return 0, err
	}
	var longest time.Duration
	for _, key := range l.keys(account, ip) {
		ttl, err := rdb.PTTL(ctx, l.lockKey(key.kind, key.id)).Result()
		if err != nil {
			return 0, errs.Wrap(err)
		}
		if ttl > longest {
			longest = ttl
		}
	}
	return longest, nil
}

// countFailure adds one failure and keeps the count for window after it.
var countFailure = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
redis.call('PEXPIRE', KEYS[1], ARGV[1])
return n
`)

func (l *redisLoginLimiter) Fail(ctx context.Context, account, ip string) (time.Duration, error) {
	rdb, err := l.client(ctx)
	if err != nil {
		return 0, err
	}
	var longest time.Duration
	for _, key := range l.keys(account, ip) {
		fails, err := countFailure.Run(ctx, rdb, []string{l.failKey(key.kind, key.id)}, key.policy.Window.Milliseconds()).Int64()
		if err != nil {
			return 0, errs.Wrap(err)
		}
		lock := key.policy.LockFor(fails)
		if lock <= 0 {
			continue
		}
		if err := rdb.Set(ctx, l.lockKey(key.kind, key.id), fails, lock).Err(); err != nil {
			return 0, errs.Wrap(err)
		}
		if lock > longest {
			longest = lock
		}
	}
	return longest, nil
}

func (l *redisLoginLimiter) Succeed(ctx context.Context, account string) error {
	if account == "" {
		return nil
	}
	rdb, err := l.client(ctx)
	if err != nil {
		return err
	}
	return errs.Wrap(rdb.Del(ctx, l.failKey("account", account), l.lockKey("account", account)).Err())
}

type loginKey struct {
	kind, id string
	policy   LoginPolicy
}

func (l *redisLoginLimiter) keys(account, ip string) []loginKey {
	keys := make([]loginKey, 0, 2)
	if account != "" {
		keys = append(keys, loginKey{"account", account, l.account})
	}
	if ip != "" {
		keys = append(keys, loginKey{"ip", ip, l.ip})
	}
	return keys
}

// Sign-in uses these three around a password comparison. account is what the limit counts per
// account (a user ID, an admin account name) and may be empty when the account is unknown;
// ip may be empty when there is no client address (a password change).

// LoginLocked refuses before any password is compared while the account or IP is locked, so
// guessing during a lock learns nothing, not even with the right password.
func LoginLocked(ctx context.Context, limiter LoginLimiter, account, ip string) error {
	wait, err := limiter.Locked(ctx, account, ip)
	if err != nil {
		return err
	}
	if wait > 0 {
		return loginLockedError(wait)
	}
	return nil
}

// LoginFailed counts a wrong password (or an unknown account) and returns wrong, or the lock
// it started.
func LoginFailed(ctx context.Context, limiter LoginLimiter, account, ip string, wrong error) error {
	wait, err := limiter.Fail(ctx, account, ip)
	if err != nil {
		return err
	}
	if wait > 0 {
		log.ZWarn(ctx, "password sign-in locked after repeated failures", nil, "account", account, "ip", ip, "lock", wait)
		return loginLockedError(wait)
	}
	return wrong
}

// LoginSucceeded clears the account's failures; a failure to clear them is only logged.
func LoginSucceeded(ctx context.Context, limiter LoginLimiter, account string) {
	if err := limiter.Succeed(ctx, account); err != nil {
		log.ZWarn(ctx, "clear password failures", err, "account", account)
	}
}

// loginLockedError is ErrLoginLocked with the whole seconds to wait as errDlt.
func loginLockedError(wait time.Duration) error {
	seconds := int64((wait + time.Second - 1) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return eerrs.ErrLoginLocked.WrapMsg(strconv.FormatInt(seconds, 10))
}
