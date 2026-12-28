package cache

import (
	"context"
	"time"

	"github.com/openimsdk/tools/errs"
	"github.com/redis/go-redis/v9"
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

// Default policies, used for any value the configuration leaves at zero (loginlimit.Policies).
// They are the only place the defaults are written: config.LoginLimit and the config files refer
// here.
var (
	DefaultAccountLoginPolicy = LoginPolicy{MaxFails: 5, BaseLock: time.Minute, MaxLock: time.Hour, Window: 24 * time.Hour}
	DefaultIPLoginPolicy      = LoginPolicy{MaxFails: 30, BaseLock: time.Minute, MaxLock: time.Hour, Window: 24 * time.Hour}
)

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
