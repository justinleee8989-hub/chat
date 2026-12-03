package chat

import (
	"context"
	"encoding/hex"
	"strings"
	"time"

	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
)

// Consuming a challenge binds it to one complete operation hash before the
// account journal starts. A crash can retry that exact plan, never authorize a
// different reset with the same code. This also closes ordinary verification.
func (o *VerifyCode) ConsumeForOperation(ctx context.Context, id, account, code, operation string, limit int, now time.Time) (bool, error) {
	const prefix = "xim-e2ee-reset-v1:"
	hash := strings.TrimPrefix(operation, prefix)
	decoded, err := hex.DecodeString(hash)
	if !strings.HasPrefix(operation, prefix) || err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != hash || account == "" || code == "" || limit < 1 || limit > 100 || now.IsZero() {
		return false, errs.ErrArgs.WrapMsg("invalid one-time verification operation")
	}
	objID, err := o.parseID(id)
	if err != nil {
		return false, err
	}
	filter := bson.M{"_id": objID, "account": account, "code": code, "$or": bson.A{
		bson.M{"used": true, "consumed_operation": operation},
		bson.M{"used": bson.M{"$ne": true}, "consumed_operation": bson.M{"$in": bson.A{nil, ""}}, "count": bson.M{"$lt": limit},
			"$expr": bson.M{"$and": bson.A{
				bson.M{"$lte": bson.A{"$create_time", now}},
				bson.M{"$gt": bson.A{bson.M{"$add": bson.A{"$create_time", bson.M{"$multiply": bson.A{"$duration", 1000}}}}, now}},
			}},
		},
	}}
	result, err := o.coll.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"used": true, "consumed_operation": operation}})
	if err != nil {
		return false, errs.Wrap(err)
	}
	return result.MatchedCount == 1, nil
}
