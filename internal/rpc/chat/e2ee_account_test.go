package chat

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/common/db/database"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
)

type e2eeAccountTestStore struct {
	database.E2EEDatabaseInterface
	created atomic.Int32
	reads   atomic.Int32
}

func (s *e2eeAccountTestStore) CreateAccount(_ context.Context, _ chatdb.E2EEAccount) (bool, error) {
	return s.created.Add(1) == 1, nil
}
func (s *e2eeAccountTestStore) FindPublicAccounts(_ context.Context, users []string) ([]chatdb.E2EEAccount, error) {
	s.reads.Add(1)
	return []chatdb.E2EEAccount{{UserID: users[0], AMKPublicKey: []byte{1}}}, nil
}
func (s *e2eeAccountTestStore) FindDevices(context.Context, []string) ([]chatdb.E2EEDevice, error) {
	return nil, nil
}
func (s *e2eeAccountTestStore) FindRevocations(context.Context, []string) ([]chatdb.E2EERevocation, error) {
	return nil, nil
}

type e2eeAccountTestCache struct {
	cache.E2EECache
	mu      sync.Mutex
	raw     []byte
	found   bool
	version uint64
}

func (c *e2eeAccountTestCache) LoadDirectory(context.Context, string) (cache.E2EEDirectoryCacheEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cache.E2EEDirectoryCacheEntry{Data: c.raw, Found: c.found, Version: strconv.FormatUint(c.version, 10)}, nil
}
func (c *e2eeAccountTestCache) StoreDirectory(_ context.Context, _ string, version string, raw []byte) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if version != strconv.FormatUint(c.version, 10) {
		return false, nil
	}
	c.raw, c.found = raw, true
	return true, nil
}
func (c *e2eeAccountTestCache) InvalidateDirectory(context.Context, string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.version++
	c.raw, c.found = nil, false
	return nil
}

func TestE2EEPublicDirectoryCoalescesConcurrentReads(t *testing.T) {
	store := &e2eeAccountTestStore{}
	srv := &chatSvr{e2ee: store, e2eeCache: &e2eeAccountTestCache{}}
	var workers sync.WaitGroup
	for i := 0; i < 1000; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			result, err := srv.e2eePublicDirectory(context.Background(), "owner")
			if err != nil || result == nil || result.UserID != "owner" || result.Devices == nil || result.Revocations == nil {
				t.Errorf("unexpected directory result: %v", err)
			}
		}()
	}
	workers.Wait()
	if got := store.reads.Load(); got != 1 {
		t.Fatalf("concurrent requests caused %d database reads", got)
	}
}

type unavailableE2EEDirectoryCache struct{ cache.E2EECache }

func (unavailableE2EEDirectoryCache) LoadDirectory(context.Context, string) (cache.E2EEDirectoryCacheEntry, error) {
	return cache.E2EEDirectoryCacheEntry{}, errors.New("test cache unavailable")
}
func (unavailableE2EEDirectoryCache) StoreDirectory(context.Context, string, string, []byte) (bool, error) {
	return false, errors.New("test cache unavailable")
}

func TestE2EEPublicDirectoryFallsBackWhenRedisUnavailable(t *testing.T) {
	store := &e2eeAccountTestStore{}
	srv := &chatSvr{e2ee: store, e2eeCache: unavailableE2EEDirectoryCache{}}
	result, err := srv.e2eePublicDirectory(context.Background(), "owner")
	if err != nil || result == nil || store.reads.Load() != 1 {
		t.Fatalf("directory lookup did not reach Mongo fallback: %v", err)
	}
}
