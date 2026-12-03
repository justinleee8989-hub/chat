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

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type E2EEAccounts struct {
	coll *mongo.Collection
}

func NewE2EEAccounts(ctx context.Context, db *mongo.Database) (chat.E2EEAccountStore, error) {
	coll := db.Collection(chat.E2EEAccount{}.TableName())
	_, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(true),
	})
	if err != nil {
		return nil, errs.Wrap(err)
	}
	defaults := bson.M{"revision": int64(1), "pending_mutations": []chat.E2EEAccountMutation{}, "completed_mutations": []string{}, "rejected_mutations": []chat.E2EERejectedMutation{}}
	for field, value := range defaults {
		if _, err := coll.UpdateMany(ctx, bson.M{field: bson.M{"$exists": false}}, bson.M{"$set": bson.M{field: value}}); err != nil {
			return nil, errs.Wrap(err)
		}
	}
	// Development databases from before CreateAccount wrote [] hold null here, which a reset's
	// $push refuses ({field: null} also matches a missing field).
	if _, err := coll.UpdateMany(ctx, bson.M{"previous_ssks": nil}, bson.M{"$set": bson.M{"previous_ssks": []chat.E2EEPreviousSSK{}}}); err != nil {
		return nil, errs.Wrap(err)
	}
	return &E2EEAccounts{coll: coll}, nil
}

func (s *E2EEAccounts) CreateAccount(ctx context.Context, account chat.E2EEAccount) (bool, error) {
	account.Revision = 1
	account.RejectedMutations = []chat.E2EERejectedMutation{}
	account.PendingMutations = []chat.E2EEAccountMutation{}
	account.CompletedMutations = []string{}
	account.PreviousSSKs = []chat.E2EEPreviousSSK{}
	_, err := s.coll.InsertOne(ctx, account)
	if mongo.IsDuplicateKeyError(err) {
		return false, nil
	}
	if err != nil {
		return false, errs.Wrap(err)
	}
	return true, nil
}

func (s *E2EEAccounts) FindPublicAccounts(ctx context.Context, userIDs []string) ([]chat.E2EEAccount, error) {
	return mongoutil.Find[chat.E2EEAccount](ctx, s.coll, bson.M{"user_id": bson.M{"$in": userIDs}},
		options.Find().SetProjection(bson.M{
			"user_id": 1, "amk_pub": 1, "amk_version": 1, "ssk_pub": 1, "ssk_sig": 1, "previous_ssks": 1,
		}))
}

// Routine version checks must not load recovery ciphertext or consume its quota.
func (s *E2EEAccounts) TakeAccountState(ctx context.Context, userID string) (chat.E2EEAccount, error) {
	return mongoutil.FindOne[chat.E2EEAccount](ctx, s.coll, bson.M{"user_id": userID},
		options.FindOne().SetProjection(bson.M{"user_id": 1, "backup_key_version": 1}))
}

func (s *E2EEAccounts) TakeAccountSnapshot(ctx context.Context, userID string) (chat.E2EEAccount, error) {
	return mongoutil.FindOne[chat.E2EEAccount](ctx, s.coll, bson.M{"user_id": userID})
}
