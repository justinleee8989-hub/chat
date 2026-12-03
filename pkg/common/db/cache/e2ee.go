// Copyright © 2023 OpenIM open source community. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package cache

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/redis/go-redis/v9"
)

// reserveE2EEWindow admits ARGV[1] more uses within one minute, up to ARGV[2].
var reserveE2EEWindow = redis.NewScript(`
local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - 60000)
if redis.call('ZCARD', KEYS[1]) + tonumber(ARGV[1]) > tonumber(ARGV[2]) then
  return 0
end
for i = 1, tonumber(ARGV[1]) do
  redis.call('ZADD', KEYS[1], now, ARGV[3] .. ':' .. i)
end
redis.call('PEXPIRE', KEYS[1], 60000)
return 1
`)

type E2EECache interface {
	ReserveReport(ctx context.Context, userID string) (bool, error)
	LoadDirectory(ctx context.Context, userID string) (E2EEDirectoryCacheEntry, error)
	StoreDirectory(ctx context.Context, userID, version string, directory []byte) (bool, error)
	InvalidateDirectory(ctx context.Context, userID string) error
}

type e2eeCache struct {
	// Set once Redis is reachable; it never goes back to nil.
	redis atomic.Pointer[redisClient]
}

type redisClient struct{ redis.UniversalClient }

func NewE2EECache(rdb redis.UniversalClient) E2EECache {
	c := &e2eeCache{}
	if rdb != nil {
		c.redis.Store(&redisClient{rdb})
	}
	return c
}

// ConnectE2EECache connects now or, if Redis is not up yet, keeps retrying in the
// background until ctx ends. Until then every operation fails closed, as before;
// afterwards the limits work without restarting the service.
func ConnectE2EECache(ctx context.Context, connect func(context.Context) (redis.UniversalClient, error), retry time.Duration) E2EECache {
	c := &e2eeCache{}
	rdb, err := connect(ctx)
	if err == nil {
		c.redis.Store(&redisClient{rdb})
		return c
	}
	log.ZWarn(ctx, "E2EE Redis unavailable at startup; retrying", err)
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
				c.redis.Store(&redisClient{rdb})
				log.ZInfo(ctx, "E2EE Redis connected")
				return
			}
		}
	}()
	return c
}

func (c *e2eeCache) client() redis.UniversalClient {
	if held := c.redis.Load(); held != nil {
		return held.UniversalClient
	}
	return nil
}

func (c *e2eeCache) reserve(ctx context.Context, key string, count, limit int) (bool, error) {
	rdb := c.client()
	if rdb == nil {
		return false, errs.New("E2EE Redis client unavailable")
	}
	requestID, err := uuid.NewRandom()
	if err != nil {
		return false, errs.Wrap(err)
	}
	allowed, err := reserveE2EEWindow.Run(ctx, rdb, []string{key}, count, limit, requestID.String()).Int()
	if err != nil {
		return false, errs.Wrap(err)
	}
	return allowed == 1, nil
}

func (c *e2eeCache) ReserveReport(ctx context.Context, userID string) (bool, error) {
	return c.reserve(ctx, "E2EE_REPORT:"+userID, 1, 5)
}
