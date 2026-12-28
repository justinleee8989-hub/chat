package chat

import (
	"context"
	"testing"

	"google.golang.org/grpc"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/constant"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	adminpb "github.com/openimsdk/chat/pkg/protocol/admin"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	chatClient "github.com/openimsdk/chat/pkg/rpclient/chat"
)

type signOutIM struct {
	e2eeTestIM
	signedOut []string
	tokens    []string
}

func (s *signOutIM) ForceOffLine(ctx context.Context, userID string) error {
	s.signedOut = append(s.signedOut, userID)
	token, _ := ctx.Value(constant.CtxApiToken).(string)
	s.tokens = append(s.tokens, token)
	return nil
}

// A password reset has no user token, so the sessions end with the OpenIM admin token.
func TestSignOutEndsTheUsersSessionsAsAdmin(t *testing.T) {
	im := &signOutIM{}
	if err := (imSessions{api: im}).signOut(context.Background(), "alice"); err != nil {
		t.Fatal(err)
	}
	if len(im.signedOut) != 1 || im.signedOut[0] != "alice" || im.tokens[0] != "test-token" {
		t.Fatalf("signed out %v with %v", im.signedOut, im.tokens)
	}
}

type passwordWriteDatabase struct {
	*loginDatabase
	stored string
}

func (d *passwordWriteDatabase) GetUser(context.Context, string) (*chatdb.Account, error) {
	return &chatdb.Account{UserID: "u-alice", Password: rightHash}, nil
}

func (d *passwordWriteDatabase) TakeCredentialByAccount(context.Context, string) (*chatdb.Credential, error) {
	return &chatdb.Credential{UserID: "u-alice", Account: "alice@example.com", Type: constant.CredentialEmail}, nil
}

func (d *passwordWriteDatabase) UpdatePassword(_ context.Context, _ string, sent string) error {
	d.stored = sent
	return nil
}

func (d *passwordWriteDatabase) UpdatePasswordAndDeleteVerifyCode(_ context.Context, _ string, sent string, _ string) error {
	d.stored = sent
	return nil
}

type invalidatingAdmin struct {
	loginAdmin
	invalidated []string
}

func (a *invalidatingAdmin) InvalidateToken(_ context.Context, req *adminpb.InvalidateTokenReq, _ ...grpc.CallOption) (*adminpb.InvalidateTokenResp, error) {
	a.invalidated = append(a.invalidated, req.UserID)
	return &adminpb.InvalidateTokenResp{}, nil
}

// After a password change or reset, the chat tokens and the OpenIM sessions signed in with the
// old password both end.
func TestPasswordChangeAndResetEndTheSessions(t *testing.T) {
	userCtx := context.WithValue(context.Background(), constant.RpcOpUserID, "u-alice")
	userCtx = context.WithValue(userCtx, constant.RpcOpUserType, []string{"1"})
	const testCode = "000000"
	for name, run := range map[string]func(*chatSvr) error{
		"change": func(s *chatSvr) error {
			_, err := s.ChangePassword(userCtx, &chatpb.ChangePasswordReq{CurrentPassword: "right", NewPassword: "new"})
			return err
		},
		"reset": func(s *chatSvr) error {
			_, err := s.ResetPassword(context.Background(), &chatpb.ResetPasswordReq{Email: "alice@example.com", VerifyCode: testCode, Password: "new"})
			return err
		},
	} {
		s, _, _ := loginService()
		db := &passwordWriteDatabase{loginDatabase: &loginDatabase{}}
		admin := &invalidatingAdmin{}
		im := &signOutIM{}
		s.Database, s.Admin, s.imSessions = db, chatClient.NewAdminClient(admin), imSessions{api: im}
		s.conf = config.VerifyCode{}
		s.conf.Mail.Use = constant.VerifySuperCode
		s.Code.SuperCode = testCode
		if err := run(s); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if db.stored != "new" {
			t.Fatalf("%s: stored %q; want what was sent, for the database to hash", name, db.stored)
		}
		if len(admin.invalidated) != 1 || admin.invalidated[0] != "u-alice" {
			t.Fatalf("%s: chat tokens invalidated for %v", name, admin.invalidated)
		}
		if len(im.signedOut) != 1 || im.signedOut[0] != "u-alice" {
			t.Fatalf("%s: OpenIM sessions ended for %v", name, im.signedOut)
		}
	}
}
