package cache

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/openimsdk/chat/pkg/common/config"
)

func TestLoginPolicyLockEscalatesAndCaps(t *testing.T) {
	p := DefaultAccountLoginPolicy
	cases := map[int64]time.Duration{
		0: 0, 4: 0,
		5: time.Minute, 6: 2 * time.Minute, 7: 4 * time.Minute, 10: 32 * time.Minute,
		11: time.Hour, 12: time.Hour, 1000: time.Hour,
	}
	for fails, want := range cases {
		if got := p.LockFor(fails); got != want {
			t.Fatalf("LockFor(%d) = %v; want %v", fails, got, want)
		}
	}
}

func TestLoginPoliciesDefaultsAndOverrides(t *testing.T) {
	account, ip := LoginPolicies(config.LoginLimit{})
	if account != DefaultAccountLoginPolicy || ip != DefaultIPLoginPolicy {
		t.Fatalf("defaults: %+v %+v", account, ip)
	}
	if ip.MaxFails <= account.MaxFails {
		t.Fatal("the IP limit should be looser than the account limit")
	}
	account, _ = LoginPolicies(config.LoginLimit{AccountMaxFails: 3, BaseLockSeconds: 10, MaxLockSeconds: 5})
	if account.MaxFails != 3 || account.BaseLock != 10*time.Second || account.MaxLock != 10*time.Second {
		t.Fatalf("overrides: %+v", account)
	}
}

func TestLoginLimiterWithoutRedisFailsClosed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	limiter := NewLoginLimiter(ConnectRedis(ctx, func(context.Context) (redis.UniversalClient, error) {
		return nil, os.ErrNotExist
	}, time.Hour), "user", LoginPolicy{}, LoginPolicy{})
	if _, err := limiter.Locked(context.Background(), "a", "1.2.3.4"); err == nil {
		t.Fatal("Locked without Redis did not fail")
	}
	if _, err := limiter.Fail(context.Background(), "a", "1.2.3.4"); err == nil {
		t.Fatal("Fail without Redis did not fail")
	}
}

func TestLoginLimiterRedis(t *testing.T) {
	addr := os.Getenv("E2EE_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("E2EE_TEST_REDIS_ADDR is not set")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		t.Fatal("test Redis must use IPv4 loopback")
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()
	scope := "test-" + uuid.NewString()
	limiter := NewLoginLimiter(FixedRedis(rdb), scope, LoginPolicy{MaxFails: 2, BaseLock: time.Minute}, LoginPolicy{MaxFails: 3, BaseLock: time.Minute})
	if lock, err := limiter.Fail(ctx, "acc", "ip"); err != nil || lock != 0 {
		t.Fatalf("first failure: %v %v", lock, err)
	}
	if lock, err := limiter.Fail(ctx, "acc", "ip"); err != nil || lock != time.Minute {
		t.Fatalf("second failure: %v %v", lock, err)
	}
	if wait, err := limiter.Locked(ctx, "acc", ""); err != nil || wait <= 0 {
		t.Fatalf("account not locked: %v %v", wait, err)
	}
	if err := limiter.Succeed(ctx, "acc"); err != nil {
		t.Fatal(err)
	}
	if wait, err := limiter.Locked(ctx, "acc", ""); err != nil || wait > 0 {
		t.Fatalf("account still locked after success: %v %v", wait, err)
	}
	if lock, err := limiter.Fail(ctx, "", "ip"); err != nil || lock != time.Minute {
		t.Fatalf("IP third failure: %v %v", lock, err)
	}
}
