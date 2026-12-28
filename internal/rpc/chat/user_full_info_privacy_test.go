package chat

import (
	"context"
	"testing"

	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/protocol/common"
	"google.golang.org/protobuf/proto"
)

func TestRedactFullInfoForOthersKeepsOnlyPublicFields(t *testing.T) {
	users := []*common.UserFullInfo{
		{UserID: "actor-1", Email: "self@example.test", PhoneNumber: "13800000001", AreaCode: "+86"},
		{
			UserID: "other-2", Account: "other", Nickname: "Other", Email: "other@example.test",
			PhoneNumber: "13800000002", AreaCode: "+86", Bio: "hi", Birth: 1, BirthVisibility: 1,
			AllowBeep: 1, AllowVibration: 1, GlobalRecvMsgOpt: 2, RegisterType: 1, AllowLastSeen: 2,
			AutoDelete: 60, TwoStep: true, AllowAddFriend: 1, AllowCall: 1, AllowGroupInvite: 1,
		},
	}
	redactFullInfoForOthers("actor-1", constant.NormalUser, users)
	if users[0].Email != "self@example.test" || users[0].PhoneNumber != "13800000001" || users[0].AreaCode != "+86" {
		t.Fatalf("own profile was trimmed: %+v", users[0])
	}
	want := &common.UserFullInfo{
		UserID: "other-2", Account: "other", Nickname: "Other", Bio: "hi", Birth: 1, BirthVisibility: 1,
		AllowAddFriend: 1, AllowCall: 1, AllowGroupInvite: 1,
	}
	if !proto.Equal(users[1], want) {
		t.Fatalf("other user's profile = %+v; want only public fields %+v", users[1], want)
	}
}

func TestRedactFullInfoForOthersKeepsAdminResults(t *testing.T) {
	users := []*common.UserFullInfo{{UserID: "other-2", Email: "other@example.test"}}
	redactFullInfoForOthers("admin-1", constant.AdminUser, users)
	if users[0].Email != "other@example.test" {
		t.Fatalf("admin email was redacted: %q", users[0].Email)
	}
}

func TestRedactPublicInfoEmailsForNonSelfUser(t *testing.T) {
	users := []*common.UserPublicInfo{
		{UserID: "actor-1", Email: "self@example.test"},
		{UserID: "other-2", Email: "other@example.test"},
	}
	redactPublicInfoEmails("actor-1", constant.NormalUser, users)
	if users[0].Email != "self@example.test" || users[1].Email != "" {
		t.Fatalf("non-admin public email visibility: self=%q other=%q", users[0].Email, users[1].Email)
	}
}

func TestRedactPublicInfoEmailsKeepsAdminResults(t *testing.T) {
	users := []*common.UserPublicInfo{{UserID: "other-2", Email: "other@example.test"}}
	redactPublicInfoEmails("admin-1", constant.AdminUser, users)
	if users[0].Email != "other@example.test" {
		t.Fatalf("admin public email was redacted: %q", users[0].Email)
	}
}

func TestFindUserPublicInfoRequiresActorContext(t *testing.T) {
	service := &chatSvr{}
	_, err := service.FindUserPublicInfo(context.Background(), &chatpb.FindUserPublicInfoReq{UserIDs: []string{"other-2"}})
	if err == nil {
		t.Fatal("public info query without an actor context was accepted")
	}
}
