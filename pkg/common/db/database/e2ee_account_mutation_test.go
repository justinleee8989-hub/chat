package database

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	model "github.com/openimsdk/chat/pkg/common/db/model/chat"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var errInterrupted = errors.New("simulated process interruption after persisted write")

type writeInterruption struct{ count, stop int }

func (f *writeInterruption) after(err error) error {
	if err != nil {
		return err
	}
	f.count++
	if f.count == f.stop {
		return errInterrupted
	}
	return nil
}

type interruptedAccount struct {
	chatdb.E2EEAccountStore
	fault *writeInterruption
}

func (s interruptedAccount) BeginAccountMutation(ctx context.Context, user string, plan chatdb.E2EEAccountMutation) (bool, error) {
	ok, err := s.E2EEAccountStore.BeginAccountMutation(ctx, user, plan)
	return ok, s.fault.after(err)
}
func (s interruptedAccount) CompleteAccountMutation(ctx context.Context, user, id string) error {
	return s.fault.after(s.E2EEAccountStore.CompleteAccountMutation(ctx, user, id))
}

func mutationTestDatabase(t *testing.T, ctx context.Context, configure ...func(*mongo.Database)) *e2eeDatabase {
	t.Helper()
	uri := os.Getenv("E2EE_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("E2EE_TEST_MONGO_URI is not set")
	}
	u, err := url.Parse(uri)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Fatal("test Mongo must use loopback")
	}
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	db := client.Database(fmt.Sprintf("xim_e2ee_coordinator_%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := db.Drop(c); err != nil {
			t.Error(err)
		}
		if err := client.Disconnect(c); err != nil {
			t.Error(err)
		}
	})
	accounts, err := model.NewE2EEAccounts(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	devices, err := model.NewE2EEDevices(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	d := &e2eeDatabase{E2EEAccountStore: accounts, E2EEDeviceAuthority: devices}
	now := time.Now().UTC()
	_, err = accounts.CreateAccount(ctx, chatdb.E2EEAccount{UserID: "owner", AMKPublicKey: bytes.Repeat([]byte{1}, 32), AMKVersion: 1, SSKPublicKey: bytes.Repeat([]byte{2}, 32), SSKSignature: bytes.Repeat([]byte{3}, 64), WrappedAMK: []byte{4}, WrappedSSK: []byte{5}, WrappedBackupKey: []byte{6}, BackupKeyVersion: 1, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"phone", "desktop"} {
		if err := devices.RegisterDevice(ctx, chatdb.E2EEDevice{UserID: "owner", DeviceID: id, DSKPublicKey: bytes.Repeat([]byte{7}, 32), EncryptionPublicKey: bytes.Repeat([]byte{8}, 32), Certificate: []byte("old-" + id), Platform: "test", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for _, setup := range configure {
		setup(db)
	}
	return d
}
func revokePlan(index int, device string) chatdb.E2EEAccountMutation {
	now := time.Now().UTC()
	return chatdb.E2EEAccountMutation{ID: fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(index)))), Kind: chatdb.E2EEMutationRevoke, ExpectedVersion: 1, ExpectedRevision: 1,
		ExpectedSSK: bytes.Repeat([]byte{2}, 32), CreatedAt: now, Registrations: []chatdb.E2EEDeviceRegistration{},
		Revocations: []chatdb.E2EERevocation{{UserID: "owner", DeviceID: device, Signature: bytes.Repeat([]byte{3}, 64), CreatedAt: now}}}
}

func TestE2EERevocationRecoversAfterEveryPersistedStep(t *testing.T) {
	for stop := 1; stop <= 2; stop++ {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			d := mutationTestDatabase(t, ctx)
			healthy := d.E2EEAccountStore
			d.E2EEAccountStore = interruptedAccount{healthy, &writeInterruption{stop: stop}}
			if err := d.RunAccountMutation(ctx, "owner", revokePlan(1, "desktop")); !errors.Is(err, errInterrupted) {
				t.Fatalf("interruption %d: %v", stop, err)
			}
			d.E2EEAccountStore = healthy
			if err := d.CheckActiveDevice(ctx, "owner", "desktop"); !errors.Is(err, eerrs.ErrDeviceRevoked) {
				t.Fatalf("revocation lost after interruption %d: %v", stop, err)
			}
			if err := d.CheckActiveDevice(ctx, "owner", "phone"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestE2EEConcurrentRevocationsPublishOnlyOnePlan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d := mutationTestDatabase(t, ctx)
	var accepted atomic.Int32
	var workers sync.WaitGroup
	for index := 0; index < 20; index++ {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			if won, err := d.BeginAccountMutation(ctx, "owner", revokePlan(index, "desktop")); err == nil && won {
				accepted.Add(1)
			}
		}(index)
	}
	workers.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("accepted %d plans", accepted.Load())
	}
	if err := d.RecoverAccountMutations(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
}

func TestE2EEPermanentRegistrationFailureDoesNotBlockFollowingRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d := mutationTestDatabase(t, ctx)
	plan := revokePlan(1, "desktop")
	plan.Kind = chatdb.E2EEMutationRegister
	plan.Revocations = []chatdb.E2EERevocation{}
	plan.Registrations = []chatdb.E2EEDeviceRegistration{{UserID: "owner", DeviceID: "phone", DSKPublicKey: bytes.Repeat([]byte{1}, 32), EncryptionPublicKey: bytes.Repeat([]byte{2}, 32), Certificate: []byte("conflict"), Platform: "test", CreatedAt: time.Now(), UpdatedAt: time.Now()}}
	if err := d.RunAccountMutation(ctx, "owner", plan); err == nil {
		t.Fatal("conflicting identity accepted")
	}
	state, err := d.TakeAccountMutation(ctx, "owner")
	if err != nil || len(state.Pending) != 0 || len(state.Rejected) != 1 {
		t.Fatal("permanent failure blocked account")
	}
	revoke := revokePlan(2, "desktop")
	revoke.ExpectedRevision = 2
	if err := d.RunAccountMutation(ctx, "owner", revoke); err != nil {
		t.Fatal(err)
	}
	if err := d.RunAccountMutation(ctx, "owner", plan); err == nil {
		t.Fatal("rejected request replayed")
	}
}

func TestInactivityDuringPendingRevocationDoesNotBlockRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d := mutationTestDatabase(t, ctx, func(db *mongo.Database) {
		_, err := db.Collection(chatdb.E2EEDevice{}.TableName()).UpdateOne(ctx, bson.M{"user_id": "owner", "device_id": "desktop"}, bson.M{"$set": bson.M{"last_seen_at": time.Now().Add(-chatdb.E2EEDeviceInactivity - time.Hour)}})
		if err != nil {
			t.Fatal(err)
		}
	})
	if won, err := d.BeginAccountMutation(ctx, "owner", revokePlan(771, "desktop")); err != nil || !won {
		t.Fatalf("begin revocation: %v", err)
	}
	if _, err := d.FindDevices(ctx, []string{"owner"}); err != nil {
		t.Fatal(err)
	}
	if err := d.RecoverAccountMutations(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	account, err := d.TakeAccountSnapshot(ctx, "owner")
	if err != nil || len(account.PendingMutations) != 0 {
		t.Fatalf("inactivity blocked account recovery: %v", err)
	}
	if err := d.CheckActiveDevice(ctx, "owner", "phone"); err != nil {
		t.Fatal(err)
	}
}
