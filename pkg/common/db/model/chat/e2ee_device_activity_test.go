package chat

import (
	"context"
	"errors"
	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"go.mongodb.org/mongo-driver/bson"
	"testing"
	"time"
)

func TestInactiveDevicesCannotRenewOrRegainAuthority(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	devices, err := NewE2EEDevices(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	fresh := chat.E2EEDevice{UserID: "owner", DeviceID: "phone", DSKPublicKey: []byte{1}, EncryptionPublicKey: []byte{2}, Certificate: []byte{3}, Platform: "test", CreatedAt: now, UpdatedAt: now}
	if err := devices.RegisterDevice(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	coll := db.Collection(fresh.TableName())
	previous := now.Add(-24 * time.Hour)
	if _, err := coll.UpdateOne(ctx, bson.M{"device_id": "phone"}, bson.M{"$set": bson.M{"last_seen_at": previous}}); err != nil {
		t.Fatal(err)
	}
	if err := devices.CheckActiveDevice(ctx, "owner", "phone"); err != nil {
		t.Fatal(err)
	}
	records, err := devices.FindDevices(ctx, []string{"owner"})
	if err != nil || len(records) != 1 || !records[0].LastSeenAt.Equal(previous) {
		t.Fatal("directory lookup renewed device activity")
	}
	if err := devices.TouchActiveDevice(ctx, "owner", "phone"); err != nil {
		t.Fatal(err)
	}
	records, _ = devices.FindDevices(ctx, []string{"owner"})
	if records[0].LastSeenAt.Before(now) {
		t.Fatal("own request did not renew activity")
	}
	old := now.Add(-chat.E2EEDeviceInactivity - time.Hour)
	if _, err := coll.UpdateOne(ctx, bson.M{"device_id": "phone"}, bson.M{"$set": bson.M{"last_seen_at": old}}); err != nil {
		t.Fatal(err)
	}
	if err := devices.TouchActiveDevice(ctx, "owner", "phone"); !errors.Is(err, eerrs.ErrDeviceRevoked) {
		t.Fatalf("expired device renewed: %v", err)
	}
	records, _ = devices.FindDevices(ctx, []string{"owner"})
	if records[0].Status != chat.E2EEDeviceInactive {
		t.Fatal("expired device still active")
	}
	if err := devices.RegisterDevice(ctx, fresh); !errors.Is(err, eerrs.ErrDeviceRevoked) {
		t.Fatalf("old device reactivated: %v", err)
	}
	fresh.DeviceID = "replacement"
	if err := devices.RegisterDevice(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	records, _ = devices.FindDevices(ctx, []string{"owner"})
	if len(records) != 2 || records[0].Slot != records[1].Slot {
		t.Fatal("inactive device did not release its slot")
	}
	revocations, err := devices.FindRevocations(ctx, []string{"owner"})
	if err != nil || len(revocations) != 0 {
		t.Fatal("inactivity forged a signed revocation")
	}
}

func TestDeviceActivityMigrationPreservesLastKnownTimestamp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	now := time.Now().UTC().Truncate(time.Millisecond)
	_, err := db.Collection(chat.E2EEDevice{}.TableName()).InsertOne(ctx, bson.M{"user_id": "owner", "device_id": "legacy", "status": chat.E2EEDeviceActive, "slot": 1, "updated_at": now})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewE2EEDevices(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	records, err := store.FindDevices(ctx, []string{"owner"})
	if err != nil || len(records) != 1 || !records[0].LastSeenAt.Equal(now) {
		t.Fatal("missing last-seen migration")
	}
}
