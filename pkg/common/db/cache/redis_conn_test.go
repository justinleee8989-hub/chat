package cache

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestSharedRedisAttachesRedisThatComesUpAfterStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Nothing listens here; once attached, calls fail on the network instead of "unavailable".
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", DialTimeout: 50 * time.Millisecond, MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	var attempts atomic.Int32
	c := NewE2EECache(ConnectRedis(ctx, func(context.Context) (redis.UniversalClient, error) {
		if attempts.Add(1) < 3 {
			return nil, errors.New("redis not ready")
		}
		return rdb, nil
	}, 10*time.Millisecond))

	if err := c.InvalidateDirectory(ctx, "u1"); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("before Redis is up, calls must fail closed as unavailable: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := c.InvalidateDirectory(ctx, "u1")
		if err != nil && !strings.Contains(err.Error(), "unavailable") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Redis was never attached after %d attempts: %v", attempts.Load(), err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("retries continued after connecting: %d attempts", got)
	}
}

func TestSharedRedisStopsRetryingWhenTheServiceStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var attempts atomic.Int32
	ConnectRedis(ctx, func(context.Context) (redis.UniversalClient, error) {
		attempts.Add(1)
		return nil, errors.New("redis not ready")
	}, 5*time.Millisecond)
	cancel()
	time.Sleep(30 * time.Millisecond)
	stopped := attempts.Load()
	time.Sleep(30 * time.Millisecond)
	if attempts.Load() != stopped {
		t.Fatal("retries continued after the service context ended")
	}
}
