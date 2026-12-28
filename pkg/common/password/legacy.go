package password

import (
	"context"

	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// HashLegacy replaces every stored password of coll that is not hashed by its hash. The value
// stored was what the client sent, so it is hashed as it is and nobody's password changes.
func HashLegacy(ctx context.Context, coll *mongo.Collection) error {
	cursor, err := coll.Find(ctx, LegacyFilter)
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
		hash, err := Hash(row.Password)
		if err != nil {
			return err
		}
		// Only if it is still the value read: a password changed meanwhile is already hashed.
		if _, err := coll.UpdateOne(ctx, bson.M{"_id": row.ID, "password": row.Password}, bson.M{"$set": bson.M{"password": hash}}); err != nil {
			return errs.Wrap(err)
		}
	}
	return errs.Wrap(cursor.Err())
}
