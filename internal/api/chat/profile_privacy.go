package chat

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/mctx"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/chat/pkg/protocol/common"
	"github.com/openimsdk/tools/a2r"
	"github.com/openimsdk/tools/apiresp"
)

// A user's birthday reaches only the people their "who can see my birthday" setting lets in:
// everyone, their friends, or no one. The chat RPC does not know who is whose friend, so the
// answers that carry a birthday are trimmed here, where OpenIM can be asked.

// friendsOf is the set of a user's friends as OpenIM keeps them.
type friendsOf func(ctx context.Context, userID string) (map[string]bool, error)

func (o *Api) friendsOf(ctx context.Context, userID string) (map[string]bool, error) {
	token, err := o.imApiCaller.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return nil, err
	}
	ids, err := o.imApiCaller.FriendUserIDs(mctx.WithApiToken(ctx, token), userID)
	if err != nil {
		return nil, err
	}
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set, nil
}

// birthdayShown says whether viewer may see the birthday of a user whose setting is audience.
// friendsOfUser is asked only when it matters, and at most once per user.
func birthdayShown(ctx context.Context, viewer, user string, audience int32, friends friendsOf) (bool, error) {
	if viewer == user {
		return true, nil
	}
	switch constant.BirthAudience(audience) {
	case constant.AudienceEveryone:
		return true, nil
	case constant.AudienceFriends:
		set, err := friends(ctx, user)
		if err != nil {
			return false, err
		}
		return set[viewer], nil
	default:
		return false, nil
	}
}

func hideFullInfoBirthdays(ctx context.Context, viewer string, isAdmin bool, users []*common.UserFullInfo, friends friendsOf) error {
	if isAdmin {
		return nil
	}
	for _, user := range users {
		if user == nil || user.Birth == 0 {
			continue
		}
		shown, err := birthdayShown(ctx, viewer, user.UserID, user.BirthVisibility, friends)
		if err != nil {
			return err
		}
		if !shown {
			user.Birth = 0
		}
	}
	return nil
}

// hideOthersBirthAudience drops other users' birthday setting once it has been applied: the
// RPC's redactFullInfoForOthers (internal/rpc/chat/utils.go) keeps it only so the birthday can
// be trimmed here. FindUserPublicInfo reads it from the full profile for the same reason.
func hideOthersBirthAudience(viewer string, isAdmin bool, users []*common.UserFullInfo) {
	if isAdmin {
		return
	}
	for _, user := range users {
		if user != nil && user.UserID != viewer {
			user.BirthVisibility = 0
		}
	}
}

// hidePublicInfoBirthdays trims public profiles, which do not carry the setting: audiences
// maps each user to theirs (read from their full profile).
func hidePublicInfoBirthdays(ctx context.Context, viewer string, isAdmin bool, users []*common.UserPublicInfo, audiences map[string]int32, friends friendsOf) error {
	if isAdmin {
		return nil
	}
	for _, user := range users {
		if user == nil || user.Birth == 0 {
			continue
		}
		shown, err := birthdayShown(ctx, viewer, user.UserID, audiences[user.UserID], friends)
		if err != nil {
			return err
		}
		if !shown {
			user.Birth = 0
		}
	}
	return nil
}

// cachedFriends asks OpenIM once per user for the length of one request.
func cachedFriends(friends friendsOf) friendsOf {
	cache := map[string]map[string]bool{}
	return func(ctx context.Context, userID string) (map[string]bool, error) {
		if set, ok := cache[userID]; ok {
			return set, nil
		}
		set, err := friends(ctx, userID)
		if err != nil {
			return nil, err
		}
		cache[userID] = set
		return set, nil
	}
}

func (o *Api) FindUserPublicInfo(c *gin.Context) {
	req, err := a2r.ParseRequest[chatpb.FindUserPublicInfoReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	viewer, userType, err := mctx.Check(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	resp, err := o.chatClient.FindUserPublicInfo(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	audiences := map[string]int32{}
	var others []string
	for _, user := range resp.Users {
		if user != nil && user.Birth != 0 && user.UserID != viewer {
			others = append(others, user.UserID)
		}
	}
	if len(others) > 0 {
		full, err := o.chatClient.FindUserFullInfo(c, &chatpb.FindUserFullInfoReq{UserIDs: others})
		if err != nil {
			apiresp.GinError(c, err)
			return
		}
		for _, user := range full.Users {
			audiences[user.UserID] = user.BirthVisibility
		}
	}
	if err := hidePublicInfoBirthdays(c, viewer, userType == constant.AdminUser, resp.Users, audiences, cachedFriends(o.friendsOf)); err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, resp)
}

func (o *Api) FindUserFullInfo(c *gin.Context) {
	req, err := a2r.ParseRequest[chatpb.FindUserFullInfoReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	viewer, userType, err := mctx.Check(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	resp, err := o.chatClient.FindUserFullInfo(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if err := hideFullInfoBirthdays(c, viewer, userType == constant.AdminUser, resp.Users, cachedFriends(o.friendsOf)); err != nil {
		apiresp.GinError(c, err)
		return
	}
	hideOthersBirthAudience(viewer, userType == constant.AdminUser, resp.Users)
	apiresp.GinSuccess(c, resp)
}

func (o *Api) SearchUserFullInfo(c *gin.Context) {
	req, err := a2r.ParseRequest[chatpb.SearchUserFullInfoReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	viewer, userType, err := mctx.Check(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	resp, err := o.chatClient.SearchUserFullInfo(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if err := hideFullInfoBirthdays(c, viewer, userType == constant.AdminUser, resp.Users, cachedFriends(o.friendsOf)); err != nil {
		apiresp.GinError(c, err)
		return
	}
	hideOthersBirthAudience(viewer, userType == constant.AdminUser, resp.Users)
	apiresp.GinSuccess(c, resp)
}

// Search results and contact lookups are for finding someone, not reading their profile, so
// they leave out everyone's birthday but the caller's own.

func (o *Api) SearchUserPublicInfo(c *gin.Context) {
	req, err := a2r.ParseRequest[chatpb.SearchUserPublicInfoReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	viewer, userType, err := mctx.Check(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	resp, err := o.chatClient.SearchUserPublicInfo(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if userType != constant.AdminUser {
		for _, user := range resp.Users {
			if user != nil && user.UserID != viewer {
				user.Birth = 0
			}
		}
	}
	apiresp.GinSuccess(c, resp)
}

func (o *Api) FindUserByContact(c *gin.Context) {
	req, err := a2r.ParseRequest[chatpb.FindUserByContactReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	viewer, _, err := mctx.Check(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	resp, err := o.chatClient.FindUserByContact(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if resp.User != nil && resp.User.UserID != viewer {
		resp.User.Birth = 0
	}
	apiresp.GinSuccess(c, resp)
}
