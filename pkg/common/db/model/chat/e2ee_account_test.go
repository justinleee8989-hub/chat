package chat

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
)

func TestE2EEAccountFirstDeviceRaceAndPublicProjection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, err := NewE2EEAccounts(ctx, e2eeTestDatabase(t, ctx))
	if err != nil {
		t.Fatal(err)
	}
	account := chat.E2EEAccount{
		UserID: "owner", AMKPublicKey: []byte{1}, AMKVersion: 1, SSKPublicKey: []byte{2}, SSKSignature: []byte{3},
		WrappedAMK: []byte{4}, WrappedSSK: []byte{5}, WrappedBackupKey: []byte{6}, BackupKeyVersion: 1, UpdatedAt: time.Now(),
	}
	var created atomic.Int32
	var workers sync.WaitGroup
	for i := 0; i < 32; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			ok, err := store.CreateAccount(ctx, account)
			if err != nil {
				t.Errorf("create account: %v", err)
			}
			if ok {
				created.Add(1)
			}
		}()
	}
	workers.Wait()
	if created.Load() != 1 {
		t.Fatalf("created %d accounts, want one", created.Load())
	}
	public, err := store.FindPublicAccounts(ctx, []string{"owner"})
	if err != nil || len(public) != 1 || len(public[0].AMKPublicKey) == 0 ||
		len(public[0].WrappedAMK)+len(public[0].WrappedSSK)+len(public[0].WrappedBackupKey) != 0 {
		t.Fatalf("public query did not isolate wrapped data: count=%d err=%v", len(public), err)
	}
	state, err := store.TakeAccountState(ctx, "owner")
	if err != nil || state.BackupKeyVersion != 1 || len(state.WrappedAMK)+len(state.WrappedSSK)+len(state.WrappedBackupKey)+len(state.AMKPublicKey)+len(state.SSKPublicKey) != 0 {
		t.Fatal("metadata projection loaded recovery material or public keys", err)
	}
}
