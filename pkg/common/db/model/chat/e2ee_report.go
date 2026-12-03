package chat

import (
	"bytes"
	"context"
	"encoding/hex"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

type E2EEReports struct{ coll *mongo.Collection }

func NewE2EEReports(_ context.Context, db *mongo.Database) (chatdb.E2EEReportStore, error) {
	return &E2EEReports{coll: db.Collection(chatdb.E2EEReport{}.TableName())}, nil
}
func (s *E2EEReports) PutReport(ctx context.Context, report chatdb.E2EEReport) error {
	hash, err := hex.DecodeString(report.ID)
	if err != nil || len(hash) != 32 || hex.EncodeToString(hash) != report.ID || report.Reporter == "" || report.ConversationID == "" || report.KeyVersion < 1 || report.MessageID == "" || report.SenderUserID == "" || report.SenderDeviceID == "" || len(report.Reason) == 0 || len(report.Reason) > 2000 || len(report.Envelope) == 0 || len(report.Envelope) > 1<<20 || len(report.DSKPublicKey) != 32 || len(report.Payload) == 0 || len(report.Payload) > 1<<20 || report.CreatedAt.IsZero() {
		return errs.ErrArgs.WrapMsg("invalid encrypted report record")
	}
	_, err = s.coll.InsertOne(ctx, report)
	if err == nil {
		return nil
	}
	if !mongo.IsDuplicateKeyError(err) {
		return errs.Wrap(err)
	}
	var existing chatdb.E2EEReport
	if err = s.coll.FindOne(ctx, bson.M{"_id": report.ID}).Decode(&existing); err != nil {
		return errs.Wrap(err)
	}
	if existing.Reporter != report.Reporter || existing.ConversationID != report.ConversationID || existing.KeyVersion != report.KeyVersion || existing.MessageID != report.MessageID || existing.SenderUserID != report.SenderUserID || existing.SenderDeviceID != report.SenderDeviceID || existing.Reason != report.Reason || !bytes.Equal(existing.Envelope, report.Envelope) || !bytes.Equal(existing.DSKPublicKey, report.DSKPublicKey) || !bytes.Equal(existing.Payload, report.Payload) {
		return errs.ErrArgs.WrapMsg("report identifier already has different content")
	}
	return nil
}
