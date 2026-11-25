package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/chat/pkg/protocol/common"
)

// rulesFor builds privacy rules over fixed settings and friend lists.
func rulesFor(users map[string]*common.UserPublicInfo, friends map[string][]string) privacyRules {
	return privacyRules{
		settings: func(_ context.Context, ids []string) (map[string]*common.UserPublicInfo, error) {
			found := map[string]*common.UserPublicInfo{}
			for _, id := range ids {
				if user, ok := users[id]; ok {
					found[id] = user
				}
			}
			return found, nil
		},
		friends: func(_ context.Context, id string) (map[string]bool, error) {
			set := map[string]bool{}
			for _, friend := range friends[id] {
				set[friend] = true
			}
			return set, nil
		},
	}
}

func TestFriendRequestFollowsAllowAddFriend(t *testing.T) {
	rules := rulesFor(map[string]*common.UserPublicInfo{
		"open":   {UserID: "open", AllowAddFriend: constant.OrdinaryUserAddFriendEnable},
		"closed": {UserID: "closed", AllowAddFriend: constant.OrdinaryUserAddFriendDisable},
	}, nil)
	if err := rules.friendRequest(context.Background(), "a", "open"); err != nil {
		t.Fatalf("open user refused: %v", err)
	}
	if err := rules.friendRequest(context.Background(), "a", "closed"); !errors.Is(err, eerrs.ErrRefuseFriend) {
		t.Fatalf("closed user not refused with RefuseFriend: %v", err)
	}
	if err := rules.friendRequest(context.Background(), "a", "unknown"); err != nil {
		t.Fatalf("user unknown to chat should be left to OpenIM: %v", err)
	}
}

func TestCallFollowsAllowCallAndDefaultsToFriends(t *testing.T) {
	rules := rulesFor(map[string]*common.UserPublicInfo{
		"legacy":  {UserID: "legacy", AllowCall: constant.CallAudience(0)},
		"nobody":  {UserID: "nobody", AllowCall: constant.AudienceNobody},
		"anyone":  {UserID: "anyone", AllowCall: constant.AudienceEveryone},
		"friends": {UserID: "friends", AllowCall: constant.AudienceFriends},
	}, map[string][]string{"legacy": {"pal"}, "friends": {"pal"}, "nobody": {"pal"}})
	cases := []struct {
		caller, callee string
		allowed        bool
	}{
		{"pal", "legacy", true}, {"stranger", "legacy", false},
		{"pal", "friends", true}, {"stranger", "friends", false},
		{"pal", "nobody", false}, {"stranger", "anyone", true},
	}
	for _, tc := range cases {
		err := rules.call(context.Background(), tc.caller, tc.callee)
		if tc.allowed && err != nil {
			t.Errorf("%s calling %s refused: %v", tc.caller, tc.callee, err)
		}
		if !tc.allowed && !errors.Is(err, eerrs.ErrRefuseCall) {
			t.Errorf("%s calling %s not refused with RefuseCall: %v", tc.caller, tc.callee, err)
		}
	}
}

func TestGroupInvitationListsOnlyThoseWhoRefuse(t *testing.T) {
	rules := rulesFor(map[string]*common.UserPublicInfo{
		"legacy":  {UserID: "legacy", AllowGroupInvite: constant.GroupInviteAudience(0)},
		"friends": {UserID: "friends", AllowGroupInvite: constant.AudienceFriends},
		"strict":  {UserID: "strict", AllowGroupInvite: constant.AudienceFriends},
		"nobody":  {UserID: "nobody", AllowGroupInvite: constant.AudienceNobody},
	}, map[string][]string{"friends": {"owner"}})
	refused, err := rules.groupInvitation(context.Background(), "owner", []string{"owner", "legacy", "friends", "strict", "nobody", "unknown"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(refused, ",") != "strict,nobody" {
		t.Fatalf("refused = %v, want strict and nobody", refused)
	}
	// Without an inviter (an OpenIM without the inviter patch) only "anyone" lets them in.
	refused, _ = rules.groupInvitation(context.Background(), "", []string{"legacy", "friends"})
	if strings.Join(refused, ",") != "friends" {
		t.Fatalf("refused without inviter = %v, want friends", refused)
	}
}

func TestPrivacyWebhookAnswersRefusalAsOpenIMExpects(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"groupID":"g","inviterUserID":"owner","invitedUserIDs":["nobody","legacy"]}`))
	rules := rulesFor(map[string]*common.UserPublicInfo{
		"nobody": {UserID: "nobody", AllowGroupInvite: constant.AudienceNobody},
		"legacy": {UserID: "legacy"},
	}, nil)
	if !answerPrivacyWebhook(ctx, rules, beforeInviteGroupCommand) {
		t.Fatal("invite command not handled")
	}
	var body struct {
		ErrCode  int    `json:"errCode"`
		ErrDlt   string `json:"errDlt"`
		NextCode int    `json:"nextCode"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.NextCode != 1 || body.ErrCode != eerrs.ErrRefuseGroupInvite.Code() || body.ErrDlt != "nobody" {
		t.Fatalf("unexpected answer %s", recorder.Body.String())
	}
	other, _ := gin.CreateTestContext(httptest.NewRecorder())
	if answerPrivacyWebhook(other, rules, groupReadWebhookCommand) {
		t.Fatal("group read command taken by the privacy webhook")
	}
}

func TestBirthdayShownByAudience(t *testing.T) {
	friends := func(_ context.Context, id string) (map[string]bool, error) {
		return map[string]bool{"pal": id == "u"}, nil
	}
	users := []*common.UserFullInfo{
		{UserID: "u", Birth: 1, BirthVisibility: constant.AudienceFriends},
	}
	if err := hideFullInfoBirthdays(context.Background(), "pal", false, users, friends); err != nil || users[0].Birth != 1 {
		t.Fatalf("friend lost the birthday: %v", err)
	}
	if err := hideFullInfoBirthdays(context.Background(), "stranger", false, users, friends); err != nil || users[0].Birth != 0 {
		t.Fatalf("stranger saw the birthday: %v", err)
	}
	pub := []*common.UserPublicInfo{{UserID: "u", Birth: 5}, {UserID: "me", Birth: 7}}
	_ = hidePublicInfoBirthdays(context.Background(), "me", false, pub, map[string]int32{"u": constant.AudienceNobody}, friends)
	if pub[0].Birth != 0 || pub[1].Birth != 7 {
		t.Fatalf("public birthdays = %d, %d", pub[0].Birth, pub[1].Birth)
	}
}
