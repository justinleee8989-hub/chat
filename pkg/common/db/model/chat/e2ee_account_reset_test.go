package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"go.mongodb.org/mongo-driver/bson"
)

func TestE2EEAccountResetSwapsTheSigningKeyAndKeepsTheOldOne(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	accounts, err := NewE2EEAccounts(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	old, replacement := bytes.Repeat([]byte{2}, 32), bytes.Repeat([]byte{7}, 32)
	if _, err := accounts.CreateAccount(ctx, chat.E2EEAccount{UserID: "owner", SSKPublicKey: old, BackupKeyVersion: 1, UpdatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	// A development database from before CreateAccount wrote [] holds null; opening the store fixes it.
	if _, err := db.Collection(chat.E2EEAccount{}.TableName()).UpdateOne(ctx, bson.M{"user_id": "owner"}, bson.M{"$set": bson.M{"previous_ssks": nil}}); err != nil {
		t.Fatal(err)
	}
	if accounts, err = NewE2EEAccounts(ctx, db); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	reset := chat.E2EEAccountMutation{ID: fmt.Sprintf("%x", sha256.Sum256([]byte("reset"))), Kind: chat.E2EEMutationReset, ExpectedVersion: 1, ExpectedRevision: 1, ExpectedSSK: old,
		CreatedAt: at, Registrations: []chat.E2EEDeviceRegistration{}, Revocations: []chat.E2EERevocation{},
		Reset: &chat.E2EEAccountResetPlan{SSKPublicKey: replacement, DeviceIDs: []string{"phone"}, At: at}}
	same := reset
	same.Reset = &chat.E2EEAccountResetPlan{SSKPublicKey: old, DeviceIDs: []string{}, At: at}
	same.ID = fmt.Sprintf("%x", sha256.Sum256([]byte("same")))
	if won, err := accounts.BeginAccountMutation(ctx, "owner", same); err == nil && won {
		t.Fatal("a reset kept the same signing key")
	}
	if won, err := accounts.BeginAccountMutation(ctx, "owner", reset); err != nil || !won {
		t.Fatalf("begin reset: %v", err)
	}
	if err := accounts.CompleteAccountMutation(ctx, "owner", reset.ID); err != nil {
		t.Fatal(err)
	}
	found, err := accounts.FindPublicAccounts(ctx, []string{"owner"})
	if err != nil || len(found) != 1 {
		t.Fatal(err)
	}
	account := found[0]
	if !bytes.Equal(account.SSKPublicKey, replacement) || len(account.PreviousSSKs) != 1 || !bytes.Equal(account.PreviousSSKs[0].Public, old) || !account.PreviousSSKs[0].Until.Equal(at) {
		t.Fatal("reset did not swap the signing key")
	}
	if err := accounts.CompleteAccountMutation(ctx, "owner", reset.ID); err != nil {
		t.Fatal("completing twice", err)
	}

	keys, err := NewE2EEGroupKeys(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	aek := func(version int64) chat.E2EEAccountAEK {
		return chat.E2EEAccountAEK{Version: version, Public: bytes.Repeat([]byte{byte(version)}, 32), Signature: bytes.Repeat([]byte{9}, 64), CreatedAt: at}
	}
	if _, err := keys.CreateAccountKey(ctx, chat.E2EEAccountKey{UserID: "owner", SSKPublic: old, AEKs: []chat.E2EEAccountAEK{aek(1), aek(2)}, Sealed: []byte{1}, CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	if ok, err := keys.ResetAccountKey(ctx, "owner", old, 1, replacement, aek(3), []byte{2}, at); err != nil || ok {
		t.Fatal("reset against a stale AEK version applied")
	}
	if ok, err := keys.ResetAccountKey(ctx, "owner", old, 2, replacement, aek(3), []byte{2}, at); err != nil || !ok {
		t.Fatal("reset not applied", err)
	}
	if ok, err := keys.ResetAccountKey(ctx, "owner", old, 2, replacement, aek(3), []byte{2}, at); err != nil || ok {
		t.Fatal("reset applied twice")
	}
	stored, err := keys.AccountKey(ctx, "owner")
	if err != nil || !bytes.Equal(stored.SSKPublic, replacement) || len(stored.AEKs) != 1 || stored.Current().Version != 3 || stored.Oldest() != 3 {
		t.Fatal("account key not replaced", err)
	}
}

func TestE2EEResetRevokesDevicesWithoutUnsignedRecords(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	devices, err := NewE2EEDevices(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, id := range []string{"phone", "laptop"} {
		if err := devices.RegisterDevice(ctx, chat.E2EEDevice{UserID: "owner", DeviceID: id, Platform: "android", DSKPublicKey: []byte{1},
			EncryptionPublicKey: []byte{2}, Certificate: []byte{3}, CreatedAt: now, UpdatedAt: now, LastSeenAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	// Retried as a journal step: the second run changes nothing.
	for range 2 {
		if err := devices.MarkDevicesRevoked(ctx, "owner", []string{"phone"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := devices.CheckActiveDevice(ctx, "owner", "phone"); !errors.Is(err, eerrs.ErrDeviceRevoked) {
		t.Fatal("reset device still active", err)
	}
	if err := devices.CheckActiveDevice(ctx, "owner", "laptop"); err != nil {
		t.Fatal(err)
	}
	if revocations, err := devices.FindRevocations(ctx, []string{"owner"}); err != nil || len(revocations) != 0 {
		t.Fatal("reset wrote revocation records", len(revocations), err)
	}
}
