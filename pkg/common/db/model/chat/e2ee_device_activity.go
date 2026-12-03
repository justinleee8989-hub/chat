package chat

import (
	"context"
	"time"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
)

// Read-only checks for another account/device must not renew its activity.
func (s *E2EEDevices) TouchActiveDevice(ctx context.Context, userID, deviceID string) error {
	if err := s.CheckActiveDevice(ctx, userID, deviceID); err != nil {
		return err
	}
	now := time.Now().UTC()
	result, err := s.coll.UpdateOne(ctx, bson.M{"user_id": userID, "device_id": deviceID,
		"status": chat.E2EEDeviceActive, "last_seen_at": bson.M{"$gt": now.Add(-chat.E2EEDeviceInactivity)}},
		bson.M{"$max": bson.M{"last_seen_at": now}})
	if err != nil {
		return errs.Wrap(err)
	}
	if result.MatchedCount != 1 {
		return eerrs.ErrDeviceRevoked
	}
	return nil
}

func (s *E2EEDevices) expireInactive(ctx context.Context, userIDs []string, now time.Time) error {
	if len(userIDs) == 0 {
		return nil
	}
	_, err := s.coll.UpdateMany(ctx, bson.M{"user_id": bson.M{"$in": userIDs}, "status": chat.E2EEDeviceActive,
		"last_seen_at": bson.M{"$lte": now.Add(-chat.E2EEDeviceInactivity)}},
		bson.M{"$set": bson.M{"status": chat.E2EEDeviceInactive, "updated_at": now}})
	if err != nil {
		return errs.Wrap(err)
	}
	return nil
}
