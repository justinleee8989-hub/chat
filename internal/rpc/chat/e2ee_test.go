package chat

import (
	"context"

	"github.com/openimsdk/chat/pkg/common/db/database"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/tools/errs"
)

type e2eeTestIM struct{ imapi.CallerInterface }

func (e2eeTestIM) ImAdminTokenWithDefaultAdmin(context.Context) (string, error) {
	return "test-token", nil
}

func (e2eeTestIM) FriendUserIDs(context.Context, string) ([]string, error) {
	return []string{"bob"}, nil
}

type e2eeTestStore struct {
	database.E2EEDatabaseInterface
}

func (s *e2eeTestStore) CheckActiveDevice(_ context.Context, user, device string) error {
	if user == "alice" && device == "phone" || user == "bob" && device == "tablet" {
		return nil
	}
	return errs.ErrNoPermission
}

func (s *e2eeTestStore) FindPublicAccounts(_ context.Context, ids []string) ([]chatdb.E2EEAccount, error) {
	return []chatdb.E2EEAccount{{UserID: ids[0]}}, nil
}
func (s *e2eeTestStore) FindDevices(_ context.Context, ids []string) ([]chatdb.E2EEDevice, error) {
	device := "tablet"
	if ids[0] == "alice" {
		device = "phone"
	}
	return []chatdb.E2EEDevice{{UserID: ids[0], DeviceID: device, Status: 1}}, nil
}
func (s *e2eeTestStore) FindRevocations(context.Context, []string) ([]chatdb.E2EERevocation, error) {
	return nil, nil
}

func (s *e2eeTestStore) TouchActiveDevice(ctx context.Context, user, device string) error {
	return s.CheckActiveDevice(ctx, user, device)
}
