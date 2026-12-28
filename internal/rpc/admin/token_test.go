package admin

import (
	"context"
	"errors"
	"testing"

	"github.com/openimsdk/tools/errs"

	"github.com/openimsdk/chat/pkg/common/constant"
	adminpb "github.com/openimsdk/chat/pkg/protocol/admin"
)

func TestCreateTokenTakesOnlyNormalOrAUsersPendingState(t *testing.T) {
	srv := &adminServer{}
	for name, req := range map[string]*adminpb.CreateTokenReq{
		"an unknown state":      {UserID: "u", UserType: constant.NormalUser, State: 7},
		"a pending admin token": {UserID: "a", UserType: constant.AdminUser, State: constant.PendingChatToken},
	} {
		if _, err := srv.CreateToken(context.Background(), req); !errors.Is(err, errs.ErrArgs) {
			t.Fatalf("%s: %v; want ErrArgs", name, err)
		}
	}
}
