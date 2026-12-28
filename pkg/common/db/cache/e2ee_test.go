package cache

import (
	"context"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestE2EEReportBudgetIsAtomicPerUser(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	limiter := NewE2EECache(FixedRedis(rdb))
	owner := uuid.NewString()
	var accepted atomic.Int32
	var workers sync.WaitGroup
	for i := 0; i < 100; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			allowed, err := limiter.ReserveReport(ctx, owner)
			if err != nil {
				t.Error(err)
				return
			}
			if allowed {
				accepted.Add(1)
			}
		}()
	}
	workers.Wait()
	if accepted.Load() != 5 {
		t.Fatalf("accepted %d reports", accepted.Load())
	}
	if ok, err := limiter.ReserveReport(ctx, uuid.NewString()); err != nil || !ok {
		t.Fatal("report exhausted another user", err)
	}
	ttl, err := rdb.TTL(ctx, "E2EE_REPORT:"+owner).Result()
	if err != nil || ttl <= 0 || ttl > time.Minute {
		t.Fatal("unbounded report throttle", ttl, err)
	}
}
