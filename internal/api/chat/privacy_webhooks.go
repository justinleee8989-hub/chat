package chat

import (
	"context"
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/chat/pkg/protocol/common"
	"github.com/openimsdk/tools/errs"
)

// The privacy settings "who can add me as a friend", "who can call me" and "who can add me to a
// group" are kept by the chat service and enforced where the action happens: OpenIM asks here
// before a friend request, a group invitation or a new group (its before-webhooks, pointed at
// /callback/openim_webhook/<secret>), and the call authority asks before a one-to-one call.
//
// OpenIM is configured with, besides the webhook URL:
//
//	webhooks.beforeAddFriend.enable: true
//	webhooks.beforeInviteUserToGroup.enable: true
//	webhooks.beforeCreateGroup.enable: true
//
// and failedContinue: false on all three, so the action is refused, not let through, when this
// service cannot be reached (local-deploy/compose.settings-privacy.yaml sets both).
//
// The invitation webhook needs OpenIM to send inviterUserID (open-im-server
// feat/invite-webhook-inviter); without it, an invitation is let through only to people who
// accept one from anyone.
const (
	beforeAddFriendCommand   = "callbackBeforeAddFriendCommand"
	beforeInviteGroupCommand = "callbackBeforeInviteJoinGroupCommand"
	beforeCreateGroupCommand = "callbackBeforeCreateGroupCommand"
	privacyWebhookActor      = "chat-privacy"
)

// privacyRules answers whether someone may do something to a user, by that user's settings.
type privacyRules struct {
	// settings are the users' public profiles, which carry their privacy choices.
	settings func(ctx context.Context, userIDs []string) (map[string]*common.UserPublicInfo, error)
	friends  friendsOf
}

func (o *Api) privacyRules() privacyRules {
	return privacyRules{
		settings: func(ctx context.Context, userIDs []string) (map[string]*common.UserPublicInfo, error) {
			resp, err := o.chatClient.FindUserPublicInfo(mctx.WithAdminUser(ctx, privacyWebhookActor), &chatpb.FindUserPublicInfoReq{UserIDs: userIDs})
			if err != nil {
				return nil, err
			}
			found := make(map[string]*common.UserPublicInfo, len(resp.Users))
			for _, user := range resp.Users {
				if user != nil {
					found[user.UserID] = user
				}
			}
			return found, nil
		},
		friends: cachedFriends(o.friendsOf),
	}
}

// admits says whether actor is in the audience a user chose; friendship is the user's own list.
func (p privacyRules) admits(ctx context.Context, user, actor string, audience int32) (bool, error) {
	switch audience {
	case constant.AudienceEveryone:
		return true, nil
	case constant.AudienceFriends:
		if actor == "" {
			return false, nil
		}
		set, err := p.friends(ctx, user)
		if err != nil {
			return false, err
		}
		return set[actor], nil
	default:
		return false, nil
	}
}

// friendRequest is refused when the user does not take friend requests.
func (p privacyRules) friendRequest(ctx context.Context, from, to string) error {
	users, err := p.settings(ctx, []string{to})
	if err != nil {
		return err
	}
	// A user the chat service does not know (a bot, an OpenIM-only account) is left to OpenIM.
	if user := users[to]; user != nil && user.AllowAddFriend != constant.OrdinaryUserAddFriendEnable {
		return eerrs.ErrRefuseFriend.WrapMsg("user does not take friend requests")
	}
	return nil
}

// call is refused when the callee does not take calls from the caller.
func (p privacyRules) call(ctx context.Context, caller, callee string) error {
	users, err := p.settings(ctx, []string{callee})
	if err != nil {
		return err
	}
	user := users[callee]
	if user == nil {
		return nil
	}
	ok, err := p.admits(ctx, callee, caller, constant.CallAudience(user.AllowCall))
	if err != nil {
		return err
	}
	if !ok {
		return eerrs.ErrRefuseCall.WrapMsg("user does not take calls from the caller")
	}
	return nil
}

// groupInvitation lists the invited users who do not let inviter add them to a group.
func (p privacyRules) groupInvitation(ctx context.Context, inviter string, invited []string) ([]string, error) {
	var others []string
	for _, id := range invited {
		if id != "" && id != inviter {
			others = append(others, id)
		}
	}
	if len(others) == 0 {
		return nil, nil
	}
	users, err := p.settings(ctx, others)
	if err != nil {
		return nil, err
	}
	var refused []string
	for _, id := range others {
		user := users[id]
		if user == nil {
			continue
		}
		ok, err := p.admits(ctx, id, inviter, constant.GroupInviteAudience(user.AllowGroupInvite))
		if err != nil {
			return nil, err
		}
		if !ok {
			refused = append(refused, id)
		}
	}
	return refused, nil
}

type beforeAddFriendReq struct {
	FromUserID string `json:"fromUserID"`
	ToUserID   string `json:"toUserID"`
}

type beforeInviteGroupReq struct {
	GroupID        string   `json:"groupID"`
	InviterUserID  string   `json:"inviterUserID"`
	InvitedUserIDs []string `json:"invitedUserIDs"`
}

type beforeCreateGroupReq struct {
	OwnerUserID    string `json:"ownerUserID"`
	InitMemberList []struct {
		UserID string `json:"userID"`
	} `json:"initMemberList"`
}

// privacyWebhook handles OpenIM's before-webhooks for the privacy settings. handled is false
// for any other command. A refusal is answered as OpenIM expects (nextCode 1 with the code);
// for a group, errDlt lists the users who refused, comma-separated.
func (o *Api) privacyWebhook(c *gin.Context, command string) (handled bool) {
	if o.presenceWebhook(c, command) {
		return true
	}
	switch command {
	case beforeAddFriendCommand, beforeInviteGroupCommand, beforeCreateGroupCommand:
		return answerPrivacyWebhook(c, o.privacyRules(), command)
	}
	return false
}

func answerPrivacyWebhook(c *gin.Context, rules privacyRules, command string) (handled bool) {
	ctx := rtcOperationContext(c)
	var err error
	var refused []string
	switch command {
	case beforeAddFriendCommand:
		var req beforeAddFriendReq
		if err = c.ShouldBindJSON(&req); err == nil {
			err = rules.friendRequest(ctx, req.FromUserID, req.ToUserID)
		}
	case beforeInviteGroupCommand:
		var req beforeInviteGroupReq
		if err = c.ShouldBindJSON(&req); err == nil {
			refused, err = rules.groupInvitation(ctx, req.InviterUserID, req.InvitedUserIDs)
		}
	case beforeCreateGroupCommand:
		var req beforeCreateGroupReq
		if err = c.ShouldBindJSON(&req); err == nil {
			members := make([]string, 0, len(req.InitMemberList))
			for _, member := range req.InitMemberList {
				members = append(members, member.UserID)
			}
			refused, err = rules.groupInvitation(ctx, req.OwnerUserID, members)
		}
	default:
		return false
	}
	if err == nil && len(refused) > 0 {
		err = eerrs.ErrRefuseGroupInvite.WrapMsg("users do not let the inviter add them to a group")
	}
	if err != nil {
		var code errs.CodeError
		if !errors.As(err, &code) {
			// Asking OpenIM or the chat RPC failed; say so without their internals.
			code = errs.ErrInternalServer
		}
		c.JSON(200, gin.H{"actionCode": 0, "errCode": code.Code(), "errMsg": code.Msg(), "errDlt": strings.Join(refused, ","), "nextCode": 1})
		return true
	}
	c.JSON(200, gin.H{"actionCode": 0, "errCode": 0, "errMsg": "", "errDlt": "", "nextCode": 0})
	return true
}
