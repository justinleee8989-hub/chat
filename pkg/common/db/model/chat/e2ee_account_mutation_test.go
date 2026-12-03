package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"go.mongodb.org/mongo-driver/bson"
)

func fixtureMutation(index int) chat.E2EEAccountMutation {
	return chat.E2EEAccountMutation{
		ID: fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(index)))), Kind: chat.E2EEMutationRevoke, ExpectedVersion: 1, ExpectedRevision: 1,
		ExpectedSSK: bytes.Repeat([]byte{2}, 32), CreatedAt: time.Now().UTC(), Registrations: []chat.E2EEDeviceRegistration{},
		Revocations: []chat.E2EERevocation{{UserID: "owner", DeviceID: "lost", Signature: bytes.Repeat([]byte{3}, 64), CreatedAt: time.Now().UTC()}},
	}
}
func TestE2EEAccountMutationSerializesWritersAndLateCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	store, err := NewE2EEAccounts(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateAccount(ctx, chat.E2EEAccount{UserID: "owner", AMKPublicKey: []byte{1}, AMKVersion: 1,
		SSKPublicKey: bytes.Repeat([]byte{2}, 32), SSKSignature: []byte{3}, WrappedAMK: []byte{4}, WrappedSSK: []byte{5}, WrappedBackupKey: []byte{6}, BackupKeyVersion: 1, UpdatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	var workers sync.WaitGroup
	for index := 0; index < 100; index++ {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			won, err := store.BeginAccountMutation(ctx, "owner", fixtureMutation(index))
			if err != nil {
				t.Errorf("begin: %v", err)
				return
			}
			if won {
				accepted.Add(1)
			}
		}(index)
	}
	workers.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("accepted %d concurrent mutations", accepted.Load())
	}
	reopened, err := NewE2EEAccounts(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	state, err := reopened.TakeAccountMutation(ctx, "owner")
	if err != nil || len(state.Pending) != 1 || len(state.Pending[0].Revocations) != 1 {
		t.Fatalf("pending recovery plan missing: %v", err)
	}
	first := state.Pending[0]
	var raw bson.M
	if err := db.Collection(chat.E2EEAccount{}.TableName()).FindOne(ctx, bson.M{"user_id": "owner"}).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if raw["pending_mutations"] == nil || raw["completed_mutations"] == nil {
		t.Fatal("nullable operation arrays")
	}
	if err := reopened.CompleteAccountMutation(ctx, "owner", first.ID); err != nil {
		t.Fatal(err)
	}
	second := fixtureMutation(1001)
	second.ExpectedRevision = 2
	if won, err := reopened.BeginAccountMutation(ctx, "owner", second); err != nil || !won {
		t.Fatalf("next mutation: %v", err)
	}
	if err := reopened.CompleteAccountMutation(ctx, "owner", first.ID); err != nil {
		t.Fatal(err)
	}
	state, err = reopened.TakeAccountMutation(ctx, "owner")
	if err != nil || len(state.Pending) != 1 || state.Pending[0].ID != second.ID {
		t.Fatal("late helper cleared new operation")
	}
	if won, err := reopened.BeginAccountMutation(ctx, "owner", first); err != nil || won {
		t.Fatal("completed operation replayed")
	}
	if err := reopened.CompleteAccountMutation(ctx, "owner", second.ID); err != nil {
		t.Fatal(err)
	}
	if won, err := reopened.BeginAccountMutation(ctx, "owner", first); err != nil || won {
		t.Fatal("completed operation replayed after pending cleared")
	}
}

func TestE2EEMutationRejectsPartialAndCrossAccountPlans(t *testing.T) {
	valid := fixtureMutation(1)
	if !validAccountMutation("owner", valid) {
		t.Fatal("valid fixture rejected")
	}
	invalid := valid
	invalid.Registrations = nil
	if validAccountMutation("owner", invalid) {
		t.Fatal("nullable array accepted")
	}
	if validAccountMutation("other", valid) {
		t.Fatal("cross-account operation accepted")
	}
	invalid = valid
	invalid.CreatedAt = time.Time{}
	if validAccountMutation("owner", invalid) {
		t.Fatal("zero timestamp accepted")
	}
	invalid = valid
	invalid.Revocations = []chat.E2EERevocation{}
	if validAccountMutation("owner", invalid) {
		t.Fatal("incomplete operation accepted")
	}
}
