package chat

import (
	"context"
	"testing"
	"time"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"go.mongodb.org/mongo-driver/bson"
)

func TestE2EEDeviceInactivityExpiresAtExactBoundaryWithoutTouchingAnotherAccount(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	authority, err := NewE2EEDevices(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	store := authority.(*E2EEDevices)
	now := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	boundary := now.Add(-chat.E2EEDeviceInactivity)
	cases := []struct {
		user, device string
		seen         time.Time
		status, want int32
	}{
		{"owner", "just-active", boundary.Add(time.Millisecond), chat.E2EEDeviceActive, chat.E2EEDeviceActive},
		{"owner", "exact", boundary, chat.E2EEDeviceActive, chat.E2EEDeviceInactive},
		{"owner", "older", boundary.Add(-time.Millisecond), chat.E2EEDeviceActive, chat.E2EEDeviceInactive},
		{"owner", "revoked", boundary, chat.E2EEDeviceRevoked, chat.E2EEDeviceRevoked},
		{"other", "exact", boundary, chat.E2EEDeviceActive, chat.E2EEDeviceActive},
	}
	for index, item := range cases {
		_, err := store.coll.InsertOne(ctx, chat.E2EEDevice{
			UserID: item.user, DeviceID: item.device, Slot: int32(index + 1),
			Status: item.status, LastSeenAt: item.seen, UpdatedAt: item.seen,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := store.expireInactive(ctx, []string{"owner"}, now); err != nil {
			t.Fatal(err)
		}
		for _, item := range cases {
			var got chat.E2EEDevice
			if err := store.coll.FindOne(ctx, bson.M{"user_id": item.user, "device_id": item.device}).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if got.Status != item.want || !got.LastSeenAt.Equal(item.seen) {
				t.Fatalf("unexpected activity transition for %s/%s", item.user, item.device)
			}
			if item.status == chat.E2EEDeviceActive && item.want == chat.E2EEDeviceInactive && !got.UpdatedAt.Equal(now) {
				t.Fatal("inactivity transition did not keep its exact boundary timestamp")
			}
		}
	}
	revocations, err := store.FindRevocations(ctx, []string{"owner", "other"})
	if err != nil || len(revocations) != 0 {
		t.Fatal("inactivity fabricated a signed revocation", err)
	}
}
