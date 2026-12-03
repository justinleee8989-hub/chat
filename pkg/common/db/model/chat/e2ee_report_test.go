package chat

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"go.mongodb.org/mongo-driver/bson"
)

func TestReportRetryIsImmutableUnderConcurrentSubmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := e2eeTestDatabase(t, ctx)
	store, err := NewE2EEReports(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	report := chatdb.E2EEReport{ID: strings.Repeat("a", 64), Reporter: "owner", ConversationID: "sg_report", KeyVersion: 1, MessageID: "m1", SenderUserID: "alice", SenderDeviceID: "phone", Reason: "review", Envelope: []byte("fixture"), DSKPublicKey: bytes.Repeat([]byte{2}, 32), Payload: []byte(`{"id":"m1"}`), CreatedAt: time.Now().UTC()}
	var workers sync.WaitGroup
	for i := 0; i < 100; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := store.PutReport(ctx, report); err != nil {
				t.Error(err)
			}
		}()
	}
	workers.Wait()
	coll := db.Collection(report.TableName())
	count, err := coll.CountDocuments(ctx, bson.M{})
	if err != nil || count != 1 {
		t.Fatal("duplicate reports", count, err)
	}
	changed := report
	changed.Reason = "replaced"
	if store.PutReport(ctx, changed) == nil {
		t.Fatal("immutable report was replaced")
	}
	var saved chatdb.E2EEReport
	if err := coll.FindOne(ctx, bson.M{"_id": report.ID}).Decode(&saved); err != nil || saved.Reason != report.Reason {
		t.Fatal("stored evidence changed", err)
	}
}
