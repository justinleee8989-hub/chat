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
package chat

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/errs"
)

func TestE2EEDeviceAuthorityChecksOwnerAndState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	devices, err := NewE2EEDevices(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	items := []any{}
	for i, id := range []string{"active", "revoked", "inactive"} {
		items = append(items, chat.E2EEDevice{
			UserID: "owner", DeviceID: id, Status: int32(i + 1), Platform: "android",
			DSKPublicKey: []byte{1}, EncryptionPublicKey: []byte{2}, Certificate: []byte{3},
			CreatedAt: now, UpdatedAt: now, LastSeenAt: now,
		})
	}
	if _, err := db.Collection(chat.E2EEDevice{}.TableName()).InsertMany(ctx, items); err != nil {
		t.Fatal(err)
	}
	if err := devices.CheckActiveDevice(ctx, "owner", "active"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection(chat.E2EERevocation{}.TableName()).InsertOne(ctx, chat.E2EERevocation{
		UserID: "owner", DeviceID: "active", Signature: []byte{1}, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	var code errs.CodeError
	if err := devices.CheckActiveDevice(ctx, "owner", "active"); !errors.As(err, &code) || code.Code() != eerrs.ErrDeviceRevoked.Code() {
		t.Fatalf("revocation without status update did not take effect: %v", err)
	}
	for _, test := range []struct {
		user, device string
		want         int
	}{
		{"other", "active", errs.ErrNoPermission.Code()},
		{"owner", "missing", errs.ErrNoPermission.Code()},
		{"owner", "revoked", eerrs.ErrDeviceRevoked.Code()},
		{"owner", "inactive", eerrs.ErrDeviceRevoked.Code()},
	} {
		err := devices.CheckActiveDevice(ctx, test.user, test.device)
		var coded errs.CodeError
		if !errors.As(err, &coded) || coded.Code() != test.want {
			t.Errorf("device %s: got %v; want code %d", test.device, err, test.want)
		}
	}
}

func TestE2EEDeviceRegistrationConcurrentQuotaAndRevocationReuse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	devices, err := NewE2EEDevices(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	makeDevice := func(id string) chat.E2EEDevice {
		return chat.E2EEDevice{
			UserID: "owner", DeviceID: id, Platform: "android",
			DSKPublicKey: []byte{1}, EncryptionPublicKey: []byte{2}, Certificate: []byte{3},
			CreatedAt: now, UpdatedAt: now, LastSeenAt: now,
		}
	}
	const attempts = 60
	var registered atomic.Int32
	var workers sync.WaitGroup
	for i := 0; i < attempts; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			err := devices.RegisterDevice(ctx, makeDevice(fmt.Sprintf("device-%d", i)))
			switch {
			case err == nil:
				registered.Add(1)
			case errors.Is(err, eerrs.ErrDeviceLimit):
			default:
				t.Errorf("register: %v", err)
			}
		}(i)
	}
	workers.Wait()
	if registered.Load() != chat.E2EEMaxActiveDevices {
		t.Fatalf("registered %d devices", registered.Load())
	}
	items, err := devices.FindDevices(ctx, []string{"owner"})
	if err != nil || len(items) != int(chat.E2EEMaxActiveDevices) {
		t.Fatalf("find devices: %d, %v", len(items), err)
	}
	active := items[0]
	if err := devices.RegisterDevice(ctx, makeDevice(active.DeviceID)); err != nil {
		t.Fatalf("retry on a full account: %v", err)
	}
	record := chat.E2EERevocation{UserID: "owner", DeviceID: active.DeviceID, Signature: []byte{4}, CreatedAt: now}
	for i := 0; i < 2; i++ {
		if err := devices.RevokeDevice(ctx, record); err != nil {
			t.Fatalf("revoke or retry: %v", err)
		}
	}
	if err := devices.RegisterDevice(ctx, makeDevice("replacement")); err != nil {
		t.Fatalf("revoke did not free a slot: %v", err)
	}
	if err := devices.RegisterDevice(ctx, makeDevice(active.DeviceID)); !errors.Is(err, eerrs.ErrDeviceRevoked) {
		t.Fatalf("revoked device was allowed to register again: %v", err)
	}
	revocations, err := devices.FindRevocations(ctx, []string{"owner"})
	if err != nil || len(revocations) != 1 {
		t.Fatalf("revocation retry created extra records: %d, %v", len(revocations), err)
	}
}
