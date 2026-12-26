package cache

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/openimsdk/tools/log"
	"github.com/redis/go-redis/v9"
)

// SharedRedis is the one Redis client the caches of a service share (E2EECache, LoginLimiter),
// so they connect, fail and recover together. Until it is connected Client is nil and every
// user fails closed.
type SharedRedis struct {
	// Set once Redis is reachable; it never goes back to nil.
	rdb atomic.Pointer[redisClient]
}

type redisClient struct{ redis.UniversalClient }

// FixedRedis shares an already connected client.
func FixedRedis(rdb redis.UniversalClient) *SharedRedis {
	s := &SharedRedis{}
	if rdb != nil {
		s.rdb.Store(&redisClient{rdb})
	}
	return s
}

// ConnectRedis connects now or, if Redis is not up yet, keeps retrying every retry in the
// background until ctx ends, so the service starts without Redis and its limits begin to work
// once Redis is up, without a restart.
func ConnectRedis(ctx context.Context, connect func(context.Context) (redis.UniversalClient, error), retry time.Duration) *SharedRedis {
	s := &SharedRedis{}
	rdb, err := connect(ctx)
	if err == nil {
		s.rdb.Store(&redisClient{rdb})
		return s
	}
	log.ZWarn(ctx, "Redis unavailable at startup; retrying", err)
	go func() {
		ticker := time.NewTicker(retry)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if rdb, err := connect(ctx); err == nil {
				s.rdb.Store(&redisClient{rdb})
				log.ZInfo(ctx, "Redis connected")
				return
			}
		}
	}()
	return s
}

// Client is the connected client, or nil while Redis has not been reached yet.
func (s *SharedRedis) Client() redis.UniversalClient {
	if held := s.rdb.Load(); held != nil {
		return held.UniversalClient
	}
	return nil
}
