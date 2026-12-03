// Copyright © 2023 OpenIM open source community. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package chat

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type E2EEDevices struct {
	coll        *mongo.Collection
	revocations *mongo.Collection
}

func NewE2EEDevices(ctx context.Context, db *mongo.Database) (chat.E2EEDeviceAuthority, error) {
	coll := db.Collection(chat.E2EEDevice{}.TableName())
	_, err := coll.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "device_id", Value: 1}},
			Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "slot", Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{"status": chat.E2EEDeviceActive})},
	})
	if err != nil {
		return nil, errs.Wrap(err)
	}
	revocations := db.Collection(chat.E2EERevocation{}.TableName())
	_, err = revocations.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "user_id", Value: 1}, {Key: "device_id", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	if err != nil {
		return nil, errs.Wrap(err)
	}
	for field, value := range map[string]any{"key_version": int64(1), "acknowledged_shares": []int64{}} {
		if _, err := coll.UpdateMany(ctx, bson.M{field: bson.M{"$exists": false}}, bson.M{"$set": bson.M{field: value}}); err != nil {
			return nil, errs.Wrap(err)
		}
	}
	if _, err := coll.UpdateMany(ctx, bson.M{"last_seen_at": bson.M{"$exists": false}}, mongo.Pipeline{
		{{Key: "$set", Value: bson.M{"last_seen_at": bson.M{"$ifNull": bson.A{"$updated_at", time.Now().UTC()}}}}},
	}); err != nil {
		return nil, errs.Wrap(err)
	}
	return &E2EEDevices{coll: coll, revocations: revocations}, nil
}

func (s *E2EEDevices) RegisterDevice(ctx context.Context, device chat.E2EEDevice) error {
	if err := s.expireInactive(ctx, []string{device.UserID}, time.Now().UTC()); err != nil {
		return err
	}
	device.LastSeenAt = device.UpdatedAt
	if device.LastSeenAt.IsZero() {
		device.LastSeenAt = time.Now().UTC()
	}
	device.Status = chat.E2EEDeviceActive
	device.AcknowledgedShares = []int64{}
	if device.KeyVersion == 0 {
		device.KeyVersion = 1
	}
	identity := bson.M{"user_id": device.UserID, "device_id": device.DeviceID}
	for slot := int32(1); slot <= chat.E2EEMaxActiveDevices; slot++ {
		device.Slot = slot
		if _, err := s.coll.InsertOne(ctx, device); err == nil {
			return nil
		} else if !mongo.IsDuplicateKeyError(err) {
			return errs.Wrap(err)
		}
		// A duplicate identity is an idempotent retry only when all public
		// identity fields match. A duplicate slot means another device won.
		var existing chat.E2EEDevice
		err := s.coll.FindOne(ctx, identity).Decode(&existing)
		if errors.Is(err, mongo.ErrNoDocuments) {
			continue
		}
		if err != nil {
			return errs.Wrap(err)
		}
		if err := s.CheckActiveDevice(ctx, device.UserID, device.DeviceID); err != nil {
			return err
		}
		if existing.Platform != device.Platform || !bytes.Equal(existing.DSKPublicKey, device.DSKPublicKey) ||
			!bytes.Equal(existing.EncryptionPublicKey, device.EncryptionPublicKey) || !bytes.Equal(existing.Certificate, device.Certificate) {
			return errs.ErrArgs.WrapMsg("device identity already registered")
		}
		return nil
	}
	return eerrs.ErrDeviceLimit
}

func (s *E2EEDevices) CheckActiveDevice(ctx context.Context, userID, deviceID string) error {
	var device chat.E2EEDevice
	err := s.coll.FindOne(ctx, bson.M{"user_id": userID, "device_id": deviceID},
		options.FindOne().SetProjection(bson.M{"status": 1, "last_seen_at": 1})).Decode(&device)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return errs.ErrNoPermission.WrapMsg("device not available")
	}
	if err != nil {
		return errs.Wrap(err)
	}
	if device.Status != chat.E2EEDeviceActive {
		return eerrs.ErrDeviceRevoked.WrapMsg("device not active")
	}
	now := time.Now().UTC()
	if !device.LastSeenAt.After(now.Add(-chat.E2EEDeviceInactivity)) {
		if err := s.expireInactive(ctx, []string{userID}, now); err != nil {
			return err
		}
		// An authenticated touch may win the same timestamp boundary. Re-read
		// rather than incorrectly reporting that live device as revoked.
		if err := s.coll.FindOne(ctx, bson.M{"user_id": userID, "device_id": deviceID, "status": chat.E2EEDeviceActive, "last_seen_at": bson.M{"$gt": now.Add(-chat.E2EEDeviceInactivity)}}).Err(); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				return eerrs.ErrDeviceRevoked.WrapMsg("device inactive")
			}
			return errs.Wrap(err)
		}
	}
	// The revocation is written before the status update. Enforce it immediately,
	// including when the status write timed out and must still be retried.
	err = s.revocations.FindOne(ctx, bson.M{"user_id": userID, "device_id": deviceID},
		options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	if err != nil {
		return errs.Wrap(err)
	}
	return eerrs.ErrDeviceRevoked.WrapMsg("device not active")
}

func (s *E2EEDevices) FindDevices(ctx context.Context, userIDs []string) ([]chat.E2EEDevice, error) {
	if err := s.expireInactive(ctx, userIDs, time.Now().UTC()); err != nil {
		return nil, err
	}
	return mongoutil.Find[chat.E2EEDevice](ctx, s.coll, bson.M{"user_id": bson.M{"$in": userIDs}},
		options.Find().SetSort(bson.D{{Key: "user_id", Value: 1}, {Key: "device_id", Value: 1}}))
}

func (s *E2EEDevices) FindRevocations(ctx context.Context, userIDs []string) ([]chat.E2EERevocation, error) {
	return mongoutil.Find[chat.E2EERevocation](ctx, s.revocations, bson.M{"user_id": bson.M{"$in": userIDs}},
		options.Find().SetSort(bson.D{{Key: "user_id", Value: 1}, {Key: "device_id", Value: 1}}))
}

func (s *E2EEDevices) MarkDevicesRevoked(ctx context.Context, userID string, deviceIDs []string) error {
	if len(deviceIDs) == 0 {
		return nil
	}
	_, err := s.coll.UpdateMany(ctx, bson.M{"user_id": userID, "device_id": bson.M{"$in": deviceIDs}, "status": bson.M{"$ne": chat.E2EEDeviceRevoked}},
		bson.M{"$set": bson.M{"status": chat.E2EEDeviceRevoked, "updated_at": time.Now().UTC()}})
	return errs.Wrap(err)
}

func (s *E2EEDevices) RevokeDevice(ctx context.Context, record chat.E2EERevocation) error {
	filter := bson.M{"user_id": record.UserID, "device_id": record.DeviceID}
	err := s.coll.FindOne(ctx, filter, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return errs.ErrNoPermission.WrapMsg("device not available")
	}
	if err != nil {
		return errs.Wrap(err)
	}
	// Preserve the first signed record if two requests race or a caller retries.
	_, err = s.revocations.UpdateOne(ctx, filter, bson.M{"$setOnInsert": record}, options.Update().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		err = s.revocations.FindOne(ctx, filter, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
	}
	if err != nil {
		return errs.Wrap(err)
	}
	// Access checks already enforce the revocation if this write fails. The
	// same request can retry the status write safely.
	if _, err := s.coll.UpdateOne(ctx, bson.M{
		"user_id": record.UserID, "device_id": record.DeviceID,
		"status": bson.M{"$ne": chat.E2EEDeviceRevoked},
	}, bson.M{"$set": bson.M{"status": chat.E2EEDeviceRevoked, "updated_at": time.Now().UTC()}}); err != nil {
		return errs.Wrap(err)
	}
	return nil
}
