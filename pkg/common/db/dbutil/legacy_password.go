package dbutil

import (
	"context"

	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// legacyPasswordFilter finds the passwords written before they were hashed: what the client sent,
// kept as it was. A bcrypt hash starts with $2a$, $2b$ or $2y$.
var legacyPasswordFilter = bson.M{"password": bson.M{"$nin": bson.A{"", nil}, "$not": bson.M{"$regex": `^\$2[aby]\$`}}}

// HashLegacyPasswords replaces every "password" of coll that is not hashed by hash of it. The value
// stored was what the client sent, so it is hashed as it is and nobody's password changes. It is a
// one-off step at startup (admin-rpc, chat-rpc Start).
func HashLegacyPasswords(ctx context.Context, coll *mongo.Collection, hash func(string) (string, error)) error {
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
		hashed, err := hash(row.Password)
		if err != nil {
			return err
		}
		// Only if it is still the value read: a password changed meanwhile is already hashed.
		if _, err := coll.UpdateOne(ctx, bson.M{"_id": row.ID, "password": row.Password}, bson.M{"$set": bson.M{"password": hashed}}); err != nil {
			return errs.Wrap(err)
		}
	}
	return errs.Wrap(cursor.Err())
}
