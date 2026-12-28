package dbutil

import (
	"context"
	"time"

	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"github.com/openimsdk/chat/pkg/common/password"
)

// legacyPasswordFilter finds the passwords written before they were hashed: what the client sent,
// kept as it was. A bcrypt hash starts with $2a$, $2b$ or $2y$.
var legacyPasswordFilter = bson.M{"password": bson.M{"$nin": bson.A{"", nil}, "$not": bson.M{"$regex": `^\$2[aby]\$`}}}

// legacyPasswordTimeout bounds the migration, so a stuck database fails the start instead of
// hanging it.
const legacyPasswordTimeout = 5 * time.Minute

// HashLegacyPasswords replaces every "password" of coll that is not hashed by password.Hash of it.
// The value stored was what the client sent, so it is hashed as it is and nobody's password
// changes. It is a one-off step at startup (admin-rpc, chat-rpc Start), before anyone signs in.
func HashLegacyPasswords(ctx context.Context, coll *mongo.Collection) error {
	ctx, cancel := context.WithTimeout(ctx, legacyPasswordTimeout)
	defer cancel()
	cursor, err := coll.Find(ctx, legacyPasswordFilter)
	if err != nil {
		return errs.Wrap(err)
	}
	defer cursor.Close(ctx)
	for cursor.Next(ctx) {
		var row struct {
			ID       any    `bson:"_id"`
			Password string `bson:"password"`
		}
		if err := cursor.Decode(&row); err != nil {
			return errs.Wrap(err)
		}
		hashed, err := password.Hash(row.Password)
		if err != nil {
			return err
		}
		// Only if it is still the value read: a password changed meanwhile is already hashed, and
		// no match is not an error.
		filter := bson.M{"_id": row.ID, "password": row.Password}
		if err := mongoutil.UpdateOne(ctx, coll, filter, bson.M{"$set": bson.M{"password": hashed}}, false); err != nil {
			return err
		}
	}
	return errs.Wrap(cursor.Err())
}
