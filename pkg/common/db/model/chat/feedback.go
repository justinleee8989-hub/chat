package chat

import (
	"context"
	"time"

	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
)

func NewFeedback(db *mongo.Database) (chat.FeedbackInterface, error) {
	coll := db.Collection("feedback")
	_, err := coll.Indexes().CreateMany(context.Background(), []mongo.IndexModel{
		{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "create_time", Value: -1}}},
		{Keys: bson.D{{Key: "create_time", Value: -1}}},
	})
	if err != nil {
		return nil, errs.Wrap(err)
	}
	return &Feedback{coll: coll}, nil
}

type Feedback struct {
	coll *mongo.Collection
}

func (o *Feedback) Create(ctx context.Context, feedback *chat.Feedback) error {
	return mongoutil.InsertMany(ctx, o.coll, []*chat.Feedback{feedback})
}

func (o *Feedback) CountSince(ctx context.Context, userID string, since time.Time) (int64, error) {
	return mongoutil.Count(ctx, o.coll, bson.M{"user_id": userID, "create_time": bson.M{"$gte": since}})
}
