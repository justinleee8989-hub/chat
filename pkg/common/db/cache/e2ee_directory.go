package cache

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/google/uuid"
	"github.com/openimsdk/tools/errs"
	"github.com/redis/go-redis/v9"
)

type E2EEDirectoryCacheEntry struct {
	Data    []byte
	Found   bool
	Version string
}

// A fresh token is created even on misses. Deletion or expiry invalidates every
// earlier reader, so a delayed database result cannot repopulate an old directory.
var loadE2EEDirectory = redis.NewScript(`
local version = redis.call('HGET', KEYS[1], 'version')
if not version then
  version = ARGV[1]
  redis.call('HSET', KEYS[1], 'version', version)
  redis.call('PEXPIRE', KEYS[1], 360000)
end
local data = redis.call('HGET', KEYS[1], 'data')
if data then return {version, data, 1} end
return {version, '', 0}
`)

var storeE2EEDirectory = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'version') ~= ARGV[1] then return 0 end
redis.call('HSET', KEYS[1], 'data', ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1
`)

func e2eeDirectoryKey(userID string) string {
	// A separate namespace avoids interpreting an older string value as a hash.
	return "E2EE_DIR_V2:" + userID
}

func (c *e2eeCache) LoadDirectory(ctx context.Context, userID string) (E2EEDirectoryCacheEntry, error) {
	rdb := c.client()
	if rdb == nil {
		return E2EEDirectoryCacheEntry{}, errs.New("E2EE Redis client unavailable")
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return E2EEDirectoryCacheEntry{}, errs.Wrap(err)
	}
	values, err := loadE2EEDirectory.Run(ctx, rdb, []string{e2eeDirectoryKey(userID)}, token.String()).Slice()
	if err != nil {
		return E2EEDirectoryCacheEntry{}, errs.Wrap(err)
	}
	if len(values) != 3 {
		return E2EEDirectoryCacheEntry{}, errs.New("invalid E2EE directory cache response")
	}
	version, versionOK := values[0].(string)
	data, dataOK := values[1].(string)
	found, foundOK := values[2].(int64)
	if !versionOK || version == "" || !dataOK || !foundOK || (found != 0 && found != 1) {
		return E2EEDirectoryCacheEntry{}, errs.New("invalid E2EE directory cache response")
	}
	return E2EEDirectoryCacheEntry{Data: []byte(data), Found: found == 1, Version: version}, nil
}

func (c *e2eeCache) StoreDirectory(ctx context.Context, userID, version string, directory []byte) (bool, error) {
	rdb := c.client()
	if rdb == nil {
		return false, errs.New("E2EE Redis client unavailable")
	}
	if version == "" {
		return false, errs.New("missing E2EE directory cache version")
	}
	ttl := 5*time.Minute + time.Duration(rand.IntN(61))*time.Second
	if len(directory) == 0 {
		ttl = time.Minute
	}
	stored, err := storeE2EEDirectory.Run(ctx, rdb, []string{e2eeDirectoryKey(userID)}, version, directory, ttl.Milliseconds()).Int()
	return stored == 1, errs.Wrap(err)
}

func (c *e2eeCache) InvalidateDirectory(ctx context.Context, userID string) error {
	rdb := c.client()
	if rdb == nil {
		return errs.New("E2EE Redis client unavailable")
	}
	return errs.Wrap(rdb.Del(ctx, e2eeDirectoryKey(userID)).Err())
}
