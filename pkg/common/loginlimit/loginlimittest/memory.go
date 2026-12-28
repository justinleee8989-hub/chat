// Package loginlimittest holds an in-memory login limiter for tests; only tests import it, so it
// stays out of the service binaries.
package loginlimittest

import (
	"context"
	"time"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/common/loginlimit"
)

// MemoryLimiter is a cache.LoginLimiter kept in memory: it applies the policies the
// way the Redis one does, on a clock the test moves with Advance.
type MemoryLimiter struct {
	Account, IP cache.LoginPolicy
	fails       map[string]int64
	lockedUntil map[string]time.Time
	now         time.Time
}

// NewMemoryLimiter applies the default policies (Policies of an empty configuration).
func NewMemoryLimiter() *MemoryLimiter {
	account, ip := loginlimit.Policies(config.LoginLimit{})
	return &MemoryLimiter{Account: account, IP: ip, fails: map[string]int64{}, lockedUntil: map[string]time.Time{}, now: time.Unix(1000, 0)}
}

// Advance moves the limiter's clock on by d.
func (m *MemoryLimiter) Advance(d time.Duration) { m.now = m.now.Add(d) }

// AccountFails is the account's failures counted so far.
func (m *MemoryLimiter) AccountFails(account string) int64 { return m.fails["a:"+account] }

// AccountLock is how much longer the account stays locked; 0 when it is not.
func (m *MemoryLimiter) AccountLock(account string) time.Duration {
	return max(m.lockedUntil["a:"+account].Sub(m.now), 0)
}

func (m *MemoryLimiter) keys(account, ip string) map[string]cache.LoginPolicy {
	keys := map[string]cache.LoginPolicy{}
	if account != "" {
		keys["a:"+account] = m.Account
	}
	if ip != "" {
		keys["i:"+ip] = m.IP
	}
	return keys
}

func (m *MemoryLimiter) Locked(_ context.Context, account, ip string) (time.Duration, error) {
	var longest time.Duration
	for key := range m.keys(account, ip) {
		if wait := m.lockedUntil[key].Sub(m.now); wait > longest {
			longest = wait
		}
	}
	return longest, nil
}

func (m *MemoryLimiter) Fail(_ context.Context, account, ip string) (time.Duration, error) {
	var longest time.Duration
	for key, policy := range m.keys(account, ip) {
		m.fails[key]++
		if lock := policy.LockFor(m.fails[key]); lock > 0 {
			m.lockedUntil[key] = m.now.Add(lock)
			longest = max(longest, lock)
		}
	}
	return longest, nil
}

func (m *MemoryLimiter) Succeed(_ context.Context, account string) error {
	delete(m.fails, "a:"+account)
	delete(m.lockedUntil, "a:"+account)
	return nil
}
