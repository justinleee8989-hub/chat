package chat

import (
	"context"
	"errors"
	"time"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type E2EEGroupKeys struct {
	accounts *mongo.Collection
	keys     *mongo.Collection
	wraps    *mongo.Collection
	audits   *mongo.Collection
}

func NewE2EEGroupKeys(ctx context.Context, db *mongo.Database) (chat.E2EEGroupKeyStore, error) {
	s := &E2EEGroupKeys{
		accounts: db.Collection(chat.E2EEAccountKey{}.TableName()),
		keys:     db.Collection(chat.E2EEGroupKey{}.TableName()),
		wraps:    db.Collection(chat.E2EEGroupKeyWrap{}.TableName()),
		audits:   db.Collection(chat.E2EEAuditRequest{}.TableName()),
	}
	for coll, indexes := range map[*mongo.Collection][]mongo.IndexModel{
		s.accounts: {{Keys: bson.D{{Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(true)}},
		s.keys: {
			{Keys: bson.D{{Key: "conversation_id", Value: 1}, {Key: "version", Value: 1}}, Options: options.Index().SetUnique(true)},
		},
		s.wraps: {
			{Keys: bson.D{{Key: "conversation_id", Value: 1}, {Key: "version", Value: 1}, {Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(true)},
			{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "conversation_id", Value: 1}, {Key: "version", Value: 1}}},
		},
		s.audits: {{Keys: bson.D{{Key: "request_id", Value: 1}}, Options: options.Index().SetUnique(true)}},
	} {
		if _, err := coll.Indexes().CreateMany(ctx, indexes); err != nil {
			return nil, errs.Wrap(err)
		}
	}
	return s, nil
}

func findOne[T any](ctx context.Context, coll *mongo.Collection, filter any, opts ...*options.FindOneOptions) (*T, error) {
	var out T
	err := coll.FindOne(ctx, filter, opts...).Decode(&out)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, errs.Wrap(err)
	}
	return &out, nil
}

func findAll[T any](ctx context.Context, coll *mongo.Collection, filter any, opts ...*options.FindOptions) ([]T, error) {
	cursor, err := coll.Find(ctx, filter, opts...)
	if err != nil {
		return nil, errs.Wrap(err)
	}
	out := []T{}
	if err := cursor.All(ctx, &out); err != nil {
		return nil, errs.Wrap(err)
	}
	return out, nil
}

func (s *E2EEGroupKeys) AccountKey(ctx context.Context, userID string) (*chat.E2EEAccountKey, error) {
	return findOne[chat.E2EEAccountKey](ctx, s.accounts, bson.M{"user_id": userID})
}

func (s *E2EEGroupKeys) AccountKeys(ctx context.Context, userIDs []string) ([]chat.E2EEAccountKey, error) {
	return findAll[chat.E2EEAccountKey](ctx, s.accounts, bson.M{"user_id": bson.M{"$in": userIDs}}, options.Find().SetProjection(bson.M{"sealed": 0}))
}

func (s *E2EEGroupKeys) CreateAccountKey(ctx context.Context, key chat.E2EEAccountKey) (bool, error) {
	_, err := s.accounts.InsertOne(ctx, key)
	if mongo.IsDuplicateKeyError(err) {
		return false, nil
	}
	return err == nil, errs.Wrap(err)
}

func (s *E2EEGroupKeys) UpdateAccountKey(ctx context.Context, userID string, expectedVersion int64, aek *chat.E2EEAccountAEK, sealed []byte, now time.Time) (bool, error) {
	// Match the current (last) AEK version exactly, so two rotations cannot both apply.
	filter := bson.M{"user_id": userID, "$expr": bson.M{"$eq": bson.A{bson.M{"$last": "$aeks.version"}, expectedVersion}}}
	update := bson.M{"$set": bson.M{"sealed": sealed, "updated_at": now}}
	if aek != nil {
		update["$push"] = bson.M{"aeks": aek}
	}
	result, err := s.accounts.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, errs.Wrap(err)
	}
	return result.MatchedCount == 1, nil
}

func (s *E2EEGroupKeys) ResetAccountKey(ctx context.Context, userID string, expectedSSK []byte, expectedVersion int64, ssk []byte, aek chat.E2EEAccountAEK, sealed []byte, now time.Time) (bool, error) {
	filter := bson.M{"user_id": userID, "ssk_pub": expectedSSK, "$expr": bson.M{"$eq": bson.A{bson.M{"$last": "$aeks.version"}, expectedVersion}}}
	update := bson.M{"$set": bson.M{"ssk_pub": ssk, "aeks": []chat.E2EEAccountAEK{aek}, "sealed": sealed, "updated_at": now}}
	result, err := s.accounts.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, errs.Wrap(err)
	}
	return result.MatchedCount == 1, nil
}

func (s *E2EEGroupKeys) LatestGroupKey(ctx context.Context, conversationID string) (*chat.E2EEGroupKey, error) {
	return findOne[chat.E2EEGroupKey](ctx, s.keys, bson.M{"conversation_id": conversationID}, options.FindOne().SetSort(bson.D{{Key: "version", Value: -1}}))
}

func (s *E2EEGroupKeys) GroupKeys(ctx context.Context, conversationID string, versions []int64) ([]chat.E2EEGroupKey, error) {
	return findAll[chat.E2EEGroupKey](ctx, s.keys, bson.M{"conversation_id": conversationID, "version": bson.M{"$in": versions}}, options.Find().SetSort(bson.D{{Key: "version", Value: 1}}))
}

// GroupKeysBetween returns every version in use at some point in [from, to]: those created up to
// `to`, minus those already replaced before `from`.
func (s *E2EEGroupKeys) GroupKeysBetween(ctx context.Context, conversationID string, from, to time.Time) ([]chat.E2EEGroupKey, error) {
	all, err := findAll[chat.E2EEGroupKey](ctx, s.keys, bson.M{"conversation_id": conversationID, "created_at": bson.M{"$lte": to}}, options.Find().SetSort(bson.D{{Key: "version", Value: 1}}))
	if err != nil {
		return nil, err
	}
	out := []chat.E2EEGroupKey{}
	for i, key := range all {
		if i+1 < len(all) && all[i+1].CreatedAt.Before(from) {
			continue
		}
		out = append(out, key)
	}
	return out, nil
}

func (s *E2EEGroupKeys) InsertGroupKey(ctx context.Context, key chat.E2EEGroupKey) (bool, error) {
	_, err := s.keys.InsertOne(ctx, key)
	if mongo.IsDuplicateKeyError(err) {
		return false, nil
	}
	return err == nil, errs.Wrap(err)
}

func (s *E2EEGroupKeys) AddGroupKeyMembers(ctx context.Context, conversationID string, version int64, members []chat.E2EEGroupKeyMember) error {
	for _, member := range members {
		// Only when the account is not listed yet: its first copy's AEK version is the one a later
		// rotation is compared with (rekey).
		_, err := s.keys.UpdateOne(ctx,
			bson.M{"conversation_id": conversationID, "version": version, "members.user_id": bson.M{"$ne": member.UserID}},
			bson.M{"$push": bson.M{"members": member}})
		if err != nil {
			return errs.Wrap(err)
		}
	}
	return nil
}

func (s *E2EEGroupKeys) PutWraps(ctx context.Context, wraps []chat.E2EEGroupKeyWrap) error {
	if len(wraps) == 0 {
		return nil
	}
	models := make([]mongo.WriteModel, 0, len(wraps))
	for _, wrap := range wraps {
		// Upsert only over a copy sealed to an older AEK version; a newer or equal copy stays.
		models = append(models, mongo.NewUpdateOneModel().
			SetFilter(bson.M{"conversation_id": wrap.ConversationID, "version": wrap.Version, "user_id": wrap.UserID, "aek_version": bson.M{"$lt": wrap.AEKVersion}}).
			SetUpdate(bson.M{"$set": wrap}).SetUpsert(true))
	}
	_, err := s.wraps.BulkWrite(ctx, models, options.BulkWrite().SetOrdered(false))
	if err != nil && !onlyDuplicateKeyErrors(err) {
		return errs.Wrap(err)
	}
	return nil
}

// A duplicate key on upsert means a copy at the same or a newer AEK version is already stored.
func onlyDuplicateKeyErrors(err error) bool {
	var bulk mongo.BulkWriteException
	if !errors.As(err, &bulk) || bulk.WriteConcernError != nil {
		return false
	}
	for _, e := range bulk.WriteErrors {
		if e.Code != 11000 {
			return false
		}
	}
	return true
}

func (s *E2EEGroupKeys) Wraps(ctx context.Context, conversationID string, version int64) ([]chat.E2EEGroupKeyWrap, error) {
	return findAll[chat.E2EEGroupKeyWrap](ctx, s.wraps, bson.M{"conversation_id": conversationID, "version": version})
}

func (s *E2EEGroupKeys) UserWraps(ctx context.Context, userID, conversationID string) ([]chat.E2EEGroupKeyWrap, error) {
	return findAll[chat.E2EEGroupKeyWrap](ctx, s.wraps, bson.M{"user_id": userID, "conversation_id": conversationID}, options.Find().SetSort(bson.D{{Key: "version", Value: 1}}))
}

func (s *E2EEGroupKeys) UserWrapPage(ctx context.Context, userID, after string, conversations int) (chat.E2EEGroupKeyPage, error) {
	cursor, err := s.wraps.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"user_id": userID, "conversation_id": bson.M{"$gt": after}}}},
		{{Key: "$group", Value: bson.M{"_id": "$conversation_id"}}},
		{{Key: "$sort", Value: bson.M{"_id": 1}}},
		{{Key: "$limit", Value: conversations + 1}},
	})
	if err != nil {
		return chat.E2EEGroupKeyPage{}, errs.Wrap(err)
	}
	var ids []struct {
		ID string `bson:"_id"`
	}
	if err := cursor.All(ctx, &ids); err != nil {
		return chat.E2EEGroupKeyPage{}, errs.Wrap(err)
	}
	page := chat.E2EEGroupKeyPage{Wraps: []chat.E2EEGroupKeyWrap{}}
	if len(ids) > conversations {
		ids = ids[:conversations]
		page.Next = ids[len(ids)-1].ID
	}
	if len(ids) == 0 {
		return page, nil
	}
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = id.ID
	}
	page.Wraps, err = findAll[chat.E2EEGroupKeyWrap](ctx, s.wraps, bson.M{"user_id": userID, "conversation_id": bson.M{"$in": names}},
		options.Find().SetSort(bson.D{{Key: "conversation_id", Value: 1}, {Key: "version", Value: 1}}))
	return page, err
}

func (s *E2EEGroupKeys) CreateAuditRequest(ctx context.Context, request chat.E2EEAuditRequest) error {
	_, err := s.audits.InsertOne(ctx, request)
	return errs.Wrap(err)
}

func (s *E2EEGroupKeys) AuditRequest(ctx context.Context, id string) (*chat.E2EEAuditRequest, error) {
	return findOne[chat.E2EEAuditRequest](ctx, s.audits, bson.M{"request_id": id})
}

func (s *E2EEGroupKeys) ReviewAuditRequest(ctx context.Context, id, reviewer, status string, now time.Time) (bool, error) {
	result, err := s.audits.UpdateOne(ctx, bson.M{"request_id": id, "status": chat.E2EEAuditPending, "requested_by": bson.M{"$ne": reviewer}},
		bson.M{"$set": bson.M{"status": status, "reviewed_by": reviewer, "reviewed_at": now}})
	if err != nil {
		return false, errs.Wrap(err)
	}
	return result.ModifiedCount == 1, nil
}

func (s *E2EEGroupKeys) RecordAuditUse(ctx context.Context, id string, use chat.E2EEAuditUse) error {
	_, err := s.audits.UpdateOne(ctx, bson.M{"request_id": id}, bson.M{"$push": bson.M{"uses": use}})
	return errs.Wrap(err)
}
