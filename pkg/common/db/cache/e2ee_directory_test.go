package cache

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestDirectoryInvalidationAndExpiryRejectDelayedRefill(t *testing.T) {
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
	c := NewE2EECache(FixedRedis(rdb))
	owner := uuid.NewString()
	defer rdb.Del(ctx, e2eeDirectoryKey(owner))
	first, err := c.LoadDirectory(ctx, owner)
	if err != nil || first.Found || first.Version == "" {
		t.Fatal("cache miss did not allocate a token", err)
	}
	if err := c.InvalidateDirectory(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if stored, err := c.StoreDirectory(ctx, owner, first.Version, []byte("old")); err != nil || stored {
		t.Fatal("invalidated reader repopulated an absent key", err)
	}
	second, err := c.LoadDirectory(ctx, owner)
	if err != nil || second.Found || second.Version == first.Version {
		t.Fatal("new lookup reused an invalid token", err)
	}
	if stored, err := c.StoreDirectory(ctx, owner, second.Version, []byte("new")); err != nil || !stored {
		t.Fatal("current reader could not populate cache", err)
	}
	if stored, err := c.StoreDirectory(ctx, owner, first.Version, []byte("old")); err != nil || stored {
		t.Fatal("delayed reader overwrote new cache", err)
	}
	current, err := c.LoadDirectory(ctx, owner)
	if err != nil || !current.Found || string(current.Data) != "new" {
		t.Fatal("current directory was lost", err)
	}
	// Expire only this test's UUID key; no server clock or other data is changed.
	if err := rdb.PExpire(ctx, e2eeDirectoryKey(owner), 0).Err(); err != nil {
		t.Fatal(err)
	}
	third, err := c.LoadDirectory(ctx, owner)
	if err != nil || third.Version == second.Version || third.Found {
		t.Fatal("expiry did not fence the previous reader", err)
	}
	if stored, err := c.StoreDirectory(ctx, owner, second.Version, []byte("expired")); err != nil || stored {
		t.Fatal("expired token accepted", err)
	}
	if stored, err := c.StoreDirectory(ctx, owner, third.Version, nil); err != nil || !stored {
		t.Fatal("negative directory could not be cached", err)
	}
	negative, err := c.LoadDirectory(ctx, owner)
	if err != nil || !negative.Found || len(negative.Data) != 0 {
		t.Fatal("negative cache confused with cache miss", err)
	}
	if stored, err := c.StoreDirectory(ctx, owner, "", nil); err == nil || stored {
		t.Fatal("missing token accepted")
	}
}
