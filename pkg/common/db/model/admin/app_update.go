package admin

import (
	"context"
	"time"

	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/db/pagination"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// NewAppUpdate keeps the 热更新 entries (app_update) and which device reported which launch
// (app_update_launch, so a device counts once per update and outcome).
func NewAppUpdate(db *mongo.Database) (admindb.AppUpdateInterface, error) {
	coll := db.Collection("app_update")
	if _, err := coll.Indexes().CreateMany(context.Background(), []mongo.IndexModel{
		{Keys: bson.D{{Key: "channel", Value: 1}, {Key: "platform", Value: 1}, {Key: "runtime_version", Value: 1}, {Key: "status", Value: 1}, {Key: "commit_time", Value: -1}}},
		{Keys: bson.D{{Key: "create_time", Value: -1}}},
	}); err != nil {
		return nil, errs.Wrap(err)
	}
	launches := db.Collection("app_update_launch")
	if _, err := launches.Indexes().CreateOne(context.Background(), mongo.IndexModel{
		Keys:    bson.D{{Key: "update_id", Value: 1}, {Key: "device_id", Value: 1}, {Key: "status", Value: 1}},
		Options: options.Index().SetUnique(true),
	}); err != nil {
		return nil, errs.Wrap(err)
	}
	return &AppUpdateMgo{coll: coll, launches: launches}, nil
}

type AppUpdateMgo struct {
	coll     *mongo.Collection
	launches *mongo.Collection
}

func (a *AppUpdateMgo) Create(ctx context.Context, u *admindb.AppUpdate) error {
	return mongoutil.InsertMany(ctx, a.coll, []*admindb.AppUpdate{u})
}

func (a *AppUpdateMgo) Take(ctx context.Context, id string) (*admindb.AppUpdate, error) {
	return mongoutil.FindOne[*admindb.AppUpdate](ctx, a.coll, bson.M{"_id": id})
}

func (a *AppUpdateMgo) Published(ctx context.Context, channel, platform, runtimeVersion string, limit int64) ([]*admindb.AppUpdate, error) {
	return mongoutil.Find[*admindb.AppUpdate](ctx, a.coll,
		bson.M{"channel": channel, "platform": platform, "runtime_version": runtimeVersion, "status": admindb.AppUpdateStatusPublished},
		options.Find().SetSort(bson.D{{Key: "commit_time", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(limit).
			SetProjection(bson.M{"status": 1, "rollout_percent": 1}))
}

func (a *AppUpdateMgo) Search(ctx context.Context, f admindb.AppUpdateFilter, page pagination.Pagination) (int64, []*admindb.AppUpdate, error) {
	filter := bson.M{}
	for field, value := range map[string]string{"channel": f.Channel, "platform": f.Platform, "runtime_version": f.RuntimeVersion, "status": f.Status} {
		if value != "" {
			filter[field] = value
		}
	}
	return mongoutil.FindPage[*admindb.AppUpdate](ctx, a.coll, filter, page,
		options.Find().SetSort(bson.D{{Key: "create_time", Value: -1}}).SetProjection(bson.M{"body": 0, "signature": 0}))
}

func (a *AppUpdateMgo) Update(ctx context.Context, id string, update map[string]any) error {
	if len(update) == 0 {
		return nil
	}
	update["update_time"] = time.Now()
	return mongoutil.UpdateOne(ctx, a.coll, bson.M{"_id": id}, bson.M{"$set": update}, true)
}

// ReportLaunch records the device's report first and marks it counted only together with the
// count, so a report whose count failed is counted when the device sends it again.
func (a *AppUpdateMgo) ReportLaunch(ctx context.Context, updateID, deviceID, status string) (bool, error) {
	if n, err := mongoutil.Count(ctx, a.coll, bson.M{"_id": updateID}, options.Count().SetLimit(1)); err != nil || n == 0 {
		return false, err
	}
	key := bson.M{"update_id": updateID, "device_id": deviceID, "status": status}
	if _, err := mongoutil.UpdateOneResult(ctx, a.launches, key,
		bson.M{"$setOnInsert": bson.M{"time": time.Now(), "counted": false}},
		options.Update().SetUpsert(true)); err != nil && !mongo.IsDuplicateKeyError(errs.Unwrap(err)) {
		return false, err
	}
	// Claim the count: only one request turns counted from false to true.
	claim := bson.M{"update_id": updateID, "device_id": deviceID, "status": status, "counted": false}
	if err := a.launches.FindOneAndUpdate(ctx, claim, bson.M{"$set": bson.M{"counted": true}}).Err(); err != nil {
		if err == mongo.ErrNoDocuments {
			return false, nil
		}
		return false, errs.Wrap(err)
	}
	field := "launch_success"
	if status == admindb.AppUpdateLaunchFailure {
		field = "launch_failure"
	}
	if err := mongoutil.UpdateOne(ctx, a.coll, bson.M{"_id": updateID}, bson.M{"$inc": bson.M{field: 1}}, false); err != nil {
		// Give the claim back, so the device's next try counts it.
		_ = mongoutil.UpdateOne(context.WithoutCancel(ctx), a.launches, key, bson.M{"$set": bson.M{"counted": false}}, false)
		return false, err
	}
	return true, nil
}
