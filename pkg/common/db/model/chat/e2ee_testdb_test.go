package chat

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// e2eeTestDatabase is a fresh database on a loopback Mongo, or a skip without one.
func e2eeTestDatabase(t *testing.T, ctx context.Context) *mongo.Database {
	t.Helper()
	uri := os.Getenv("E2EE_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("E2EE_TEST_MONGO_URI is not set")
	}
	u, err := url.Parse(uri)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Fatal("E2EE_TEST_MONGO_URI must use loopback")
	}
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	db := client.Database(fmt.Sprintf("xim_e2ee_test_%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := db.Drop(cleanupCtx); err != nil {
			t.Error(err)
		}
		if err := client.Disconnect(cleanupCtx); err != nil {
			t.Error(err)
		}
	})
	return db
}
