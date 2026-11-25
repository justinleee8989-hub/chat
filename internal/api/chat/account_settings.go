package chat

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/protocol/auth"
	constantpb "github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/protocol/group"
	"github.com/openimsdk/protocol/msggateway"
	"github.com/openimsdk/protocol/relation"
	"github.com/openimsdk/protocol/sdkws"
	"github.com/openimsdk/tools/a2r"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"

	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
)

// The settings pages 意见反馈, 设备 and 注销账号. What is kept is the chat service's; what
// OpenIM holds (tokens, friends, groups, the profile it shows) is changed here, as its admin.

const (
	deletionActor = "chat-account-deletion"
	// deletedNickname is what others see for an account once it is deleted.
	deletedNickname = "已注销用户"
	// The sign-out of every device waits this long after the deletion is accepted, so the
	// device that asked gets the answer first.
	deletionSignOutDelay = 3 * time.Second
	deletionSweepEvery   = 10 * time.Minute
)

var (
	forceLogout       = imapi.NewApiCaller[auth.ForceLogoutReq, auth.ForceLogoutResp]("/auth/force_logout")
	usersOnlineStatus = imapi.NewApiCaller[msggateway.GetUsersOnlineStatusReq, onlineUsers]("/user/get_users_online_status")
	joinedGroups      = imapi.NewApiCaller[group.GetJoinedGroupListReq, group.GetJoinedGroupListResp]("/group/get_joined_group_list")
	quitGroup         = imapi.NewApiCaller[group.QuitGroupReq, group.QuitGroupResp]("/group/quit_group")
	deleteFriend      = imapi.NewApiCaller[relation.DeleteFriendReq, relation.DeleteFriendResp]("/friend/delete_friend")
	groupMembers      = imapi.NewApiCaller[group.GetGroupMemberListReq, group.GetGroupMemberListResp]("/group/get_group_member_list")
	transferGroup     = imapi.NewApiCaller[group.TransferGroupOwnerReq, group.TransferGroupOwnerResp]("/group/transfer_group")
	dismissGroup      = imapi.NewApiCaller[group.DismissGroupReq, group.DismissGroupResp]("/group/dismiss_group")
)

// onlineUsers is OpenIM's answer to get_users_online_status (a list, not its protobuf message),
// read only for the platforms: it also carries each connection's token, which must not be
// kept or logged.
type onlineUsers []struct {
	UserID               string `json:"userID"`
	DetailPlatformStatus []struct {
		PlatformID int32 `json:"platformID"`
	} `json:"detailPlatformStatus"`
}

// imAdmin is ctx with an OpenIM admin token and an operation ID.
func (o *Api) imAdmin(ctx context.Context) (context.Context, error) {
	ctx = rtcOperationContext(ctx)
	token, err := o.imApiCaller.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return nil, err
	}
	return mctx.WithApiToken(ctx, token), nil
}

func (o *Api) AddFeedback(c *gin.Context) {
	user, err := mctx.CheckUser(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	req, err := a2r.ParseRequest[chatpb.AddFeedbackReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	req.UserID = user
	if _, err = o.chatClient.AddFeedback(c, req); err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, nil)
}

type loginDevice struct {
	PlatformID int32  `json:"platformID"`
	Platform   string `json:"platform"`
	DeviceID   string `json:"deviceID"`
	IP         string `json:"ip"`
	LoginTime  int64  `json:"loginTime"`
	// Online: the platform is connected to OpenIM now.
	Online bool `json:"online"`
}

// LoginDevices lists the newest sign-in on each platform still signed in, with whether it is
// connected now.
func (o *Api) LoginDevices(c *gin.Context) {
	user, err := mctx.CheckUser(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	found, err := o.chatClient.FindLoginDevices(c, &chatpb.FindLoginDevicesReq{UserID: user})
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	online := map[int32]bool{}
	if ctx, err := o.imAdmin(c); err == nil {
		status, err := usersOnlineStatus.Call(ctx, o.imURL, &msggateway.GetUsersOnlineStatusReq{UserIDs: []string{user}})
		if err == nil {
			for _, result := range *status {
				for _, detail := range result.DetailPlatformStatus {
					online[detail.PlatformID] = true
				}
			}
		} else {
			log.ZWarn(c, "devices: online status unavailable", err)
		}
	}
	devices := make([]loginDevice, 0, len(found.Devices))
	for _, device := range found.Devices {
		devices = append(devices, loginDevice{
			PlatformID: device.PlatformID,
			Platform:   device.Platform,
			DeviceID:   device.DeviceID,
			IP:         device.Ip,
			LoginTime:  device.LoginTime,
			Online:     online[device.PlatformID],
		})
	}
	apiresp.GinSuccess(c, map[string]any{"devices": devices})
}

type signOutDevicesReq struct {
	PlatformIDs []int32 `json:"platformIDs"`
}

// SignOutDevices ends the user's OpenIM sign-in on the platforms and keeps them off the list.
func (o *Api) SignOutDevices(c *gin.Context) {
	user, err := mctx.CheckUser(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	var req signOutDevicesReq
	if err = c.ShouldBindJSON(&req); err != nil || len(req.PlatformIDs) == 0 || len(req.PlatformIDs) > 16 {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("platformIDs"))
		return
	}
	if _, err = o.chatClient.SignOutDevices(c, &chatpb.SignOutDevicesReq{UserID: user, PlatformIDs: req.PlatformIDs}); err != nil {
		apiresp.GinError(c, err)
		return
	}
	ctx, err := o.imAdmin(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	for _, id := range req.PlatformIDs {
		if _, err = forceLogout.Call(ctx, o.imURL, &auth.ForceLogoutReq{UserID: user, PlatformID: id}); err != nil {
			apiresp.GinError(c, err)
			return
		}
	}
	apiresp.GinSuccess(c, nil)
}

// userGroups is every group the user is in.
func (o *Api) userGroups(ctx context.Context, user string) ([]*sdkws.GroupInfo, error) {
	var all []*sdkws.GroupInfo
	for page := int32(1); ; page++ {
		resp, err := joinedGroups.Call(ctx, o.imURL, &group.GetJoinedGroupListReq{
			FromUserID: user,
			Pagination: &sdkws.RequestPagination{PageNumber: page, ShowNumber: 500},
		})
		if err != nil {
			return nil, err
		}
		all = append(all, resp.Groups...)
		if len(resp.Groups) < 500 {
			return all, nil
		}
	}
}

type deleteAccountReq struct {
	VerifyCode string `json:"verifyCode"`
}

// DeleteAccount asks for the account to be deleted after the grace period. The user hands over
// or dismisses the groups they own first; then every device is signed out.
func (o *Api) DeleteAccount(c *gin.Context) {
	user, err := mctx.CheckUser(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	var req deleteAccountReq
	if err = c.ShouldBindJSON(&req); err != nil || req.VerifyCode == "" {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("verifyCode"))
		return
	}
	ctx, err := o.imAdmin(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	groups, err := o.userGroups(ctx, user)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	for _, g := range groups {
		if g.OwnerUserID == user {
			apiresp.GinError(c, eerrs.ErrOwnsGroups.WrapMsg("hand over or dismiss owned groups first"))
			return
		}
	}
	resp, err := o.chatClient.ApplyDeleteAccount(c, &chatpb.ApplyDeleteAccountReq{UserID: user, VerifyCode: req.VerifyCode})
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, map[string]any{"deleteTime": resp.DeleteTime})
	// The request's context ends with the answer; the sign-out runs on its own.
	go func() {
		time.Sleep(deletionSignOutDelay)
		bg, err := o.imAdmin(context.Background())
		if err == nil {
			err = o.imApiCaller.ForceOffLine(bg, user)
		}
		if err != nil {
			log.ZWarn(context.Background(), "delete account: sign out", err, "userID", user)
		}
	}()
}

// deleteDueAccounts deletes, every few minutes, the accounts whose grace period is over.
func (o *Api) deleteDueAccounts(ctx context.Context) {
	ticker := time.NewTicker(deletionSweepEvery)
	defer ticker.Stop()
	// Once soon after starting too, so a restart does not hold deletions back a whole interval.
	select {
	case <-ctx.Done():
		return
	case <-time.After(30 * time.Second):
		o.deleteDueAccountsOnce(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			o.deleteDueAccountsOnce(ctx)
		}
	}
}

func (o *Api) deleteDueAccountsOnce(ctx context.Context) {
	ctx = mctx.WithAdminUser(rtcOperationContext(context.WithoutCancel(ctx)), deletionActor)
	due, err := o.chatClient.FindDueDeletions(ctx, &chatpb.FindDueDeletionsReq{Before: time.Now().UnixMilli(), Limit: 100})
	if err != nil {
		log.ZWarn(ctx, "delete accounts: list due", err)
		return
	}
	for _, user := range due.UserIDs {
		if err := o.deleteAccountNow(ctx, user); err != nil {
			log.ZWarn(ctx, "delete accounts: delete", err, "userID", user)
		}
	}
}

// deleteAccountNow removes the user from OpenIM's friends and groups, blanks the profile others
// see, signs them out and deletes the chat account, so the email can register again. Each step
// may be repeated: a failure is tried again on the next sweep.
func (o *Api) deleteAccountNow(ctx context.Context, user string) error {
	imCtx, err := o.imAdmin(ctx)
	if err != nil {
		return err
	}
	_ = o.imApiCaller.ForceOffLine(imCtx, user)
	friends, err := o.imApiCaller.FriendUserIDs(imCtx, user)
	if err != nil {
		return err
	}
	for _, friend := range friends {
		if _, err = deleteFriend.Call(imCtx, o.imURL, &relation.DeleteFriendReq{OwnerUserID: user, FriendUserID: friend}); err != nil {
			return err
		}
		if _, err = deleteFriend.Call(imCtx, o.imURL, &relation.DeleteFriendReq{OwnerUserID: friend, FriendUserID: user}); err != nil {
			log.ZWarn(imCtx, "delete account: friend's side", err, "userID", user, "friend", friend)
		}
	}
	groups, err := o.userGroups(imCtx, user)
	if err != nil {
		return err
	}
	for _, g := range groups {
		// The app made them hand over or dismiss their groups before asking, but one may have been
		// handed to them since. An owner cannot quit, so it goes to someone else first; a group
		// with no one else in it is dismissed instead.
		if g.OwnerUserID == user {
			dismissed, err := o.giveUpGroup(imCtx, g.GroupID, user)
			if err != nil {
				return err
			}
			if dismissed {
				continue
			}
		}
		if _, err = quitGroup.Call(imCtx, o.imURL, &group.QuitGroupReq{GroupID: g.GroupID, UserID: user}); err != nil {
			return err
		}
	}
	if err = o.imApiCaller.UpdateUserInfo(imCtx, user, deletedNickname, ""); err != nil {
		return err
	}
	_, err = o.chatClient.DelUserAccount(ctx, &chatpb.DelUserAccountReq{UserIDs: []string{user}})
	return err
}

// giveUpGroup hands a group the deleted user owns to its first admin, or else its first other
// member, and dismisses it when there is no one else; dismissed says which. A handed-over group
// still has the user as a member, to quit as usual.
func (o *Api) giveUpGroup(ctx context.Context, groupID, owner string) (dismissed bool, err error) {
	resp, err := groupMembers.Call(ctx, o.imURL, &group.GetGroupMemberListReq{
		GroupID:    groupID,
		Pagination: &sdkws.RequestPagination{PageNumber: 1, ShowNumber: 100},
	})
	if err != nil {
		return false, err
	}
	next := groupSuccessor(resp.Members, owner)
	if next == "" {
		_, err = dismissGroup.Call(ctx, o.imURL, &group.DismissGroupReq{GroupID: groupID, DeleteMember: true})
		return true, err
	}
	_, err = transferGroup.Call(ctx, o.imURL, &group.TransferGroupOwnerReq{GroupID: groupID, OldOwnerUserID: owner, NewOwnerUserID: next})
	return false, err
}

// groupSuccessor is who takes a group over from owner: an admin if there is one, else any other
// member, in the order OpenIM lists them; "" when owner is alone.
func groupSuccessor(members []*sdkws.GroupMemberFullInfo, owner string) string {
	next := ""
	for _, m := range members {
		if m == nil || m.UserID == owner {
			continue
		}
		if m.RoleLevel == constantpb.GroupAdmin {
			return m.UserID
		}
		if next == "" {
			next = m.UserID
		}
	}
	return next
}
