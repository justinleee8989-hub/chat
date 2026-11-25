package chat

import (
	"strings"
	"testing"
	"time"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/protocol/wrapperspb"
)

func TestCheckProfileSettings(t *testing.T) {
	ok := []*chat.UpdateUserInfoReq{
		{Bio: wrapperspb.String(strings.Repeat("字", constant.BioMaxLength))},
		{Birth: wrapperspb.Int64(0)},
		{Birth: wrapperspb.Int64(time.Date(1996, 5, 12, 0, 0, 0, 0, time.UTC).UnixMilli())},
		{Gender: wrapperspb.Int32(2), AllowAddFriend: wrapperspb.Int32(constant.OrdinaryUserAddFriendDisable)},
		{BirthVisibility: wrapperspb.Int32(constant.AudienceNobody), AllowCall: wrapperspb.Int32(constant.AudienceFriends), AllowGroupInvite: wrapperspb.Int32(constant.AudienceEveryone)},
	}
	for i, req := range ok {
		if err := checkProfileSettings(req); err != nil {
			t.Errorf("case %d refused: %v", i, err)
		}
	}
	bad := []*chat.UpdateUserInfoReq{
		{Bio: wrapperspb.String(strings.Repeat("a", constant.BioMaxLength+1))},
		{Birth: wrapperspb.Int64(time.Now().Add(48 * time.Hour).UnixMilli())},
		{Gender: wrapperspb.Int32(3)},
		{AllowAddFriend: wrapperspb.Int32(0)},
		{AllowCall: wrapperspb.Int32(constant.AudienceUnset)},
		{AllowGroupInvite: wrapperspb.Int32(4)},
	}
	for i, req := range bad {
		if err := checkProfileSettings(req); err == nil {
			t.Errorf("bad case %d accepted", i)
		}
	}
}

func TestUnsetAudiencesReadAsDefaults(t *testing.T) {
	if constant.BirthAudience(0) != constant.AudienceFriends || constant.CallAudience(0) != constant.AudienceFriends || constant.GroupInviteAudience(0) != constant.AudienceEveryone {
		t.Fatal("defaults changed")
	}
	if birthMilli(time.Time{}) != 0 || birthMilli(time.UnixMilli(0)) != 0 {
		t.Fatal("an unset birthday is not 0")
	}
}
