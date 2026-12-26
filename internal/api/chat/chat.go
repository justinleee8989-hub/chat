// Copyright © 2023 OpenIM open source community. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package chat

import (
	"github.com/openimsdk/chat/pkg/common/messageextras"
	"github.com/redis/go-redis/v9"
	"io"
	"sync"
	"time"

	"github.com/openimsdk/chat/internal/api/util"
	"github.com/openimsdk/chat/pkg/appupdate"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/apistruct"
	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/common/rtcauthority"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/chat/pkg/protocol/admin"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	constantpb "github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/protocol/sdkws"
	"github.com/openimsdk/tools/a2r"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
)

func New(chatClient chatpb.ChatClient, adminClient admin.AdminClient, imApiCaller imapi.CallerInterface, api *util.Api) *Api {
	return &Api{
		Api:         api,
		chatClient:  chatClient,
		adminClient: adminClient,
		imApiCaller: imApiCaller,
	}
}

type Api struct {
	reactionPolicy *messageextras.ReactionPolicy
	extrasRedis    *redis.Client
	extrasIMURL    string
	rtcAuthority   *rtcauthority.Service
	// Group read progress push (group_read_webhook.go); the limiter is replaced in tests.
	groupReadLimiter      groupReadLimiter
	groupReadDisabledOnce sync.Once
	*util.Api
	chatClient  chatpb.ChatClient
	adminClient admin.AdminClient
	// appUpdates is the update bucket (app_update.go); nil when app updates are off.
	appUpdates  *appupdate.Blobs
	imApiCaller imapi.CallerInterface
	// pairInbox keeps pairing replies for a device not on OpenIM yet (e2ee_pair_inbox.go).
	pairInbox pairInboxStore
	// pairOffers keeps who sent a pairing offer, for the trusted device (e2ee_pair_offer.go).
	pairOffers pairOfferStore
	// places names where an address is (ip_region.go); nil when its data files are missing.
	places placeLocator
	// imTokenGrants lets a sign-in that deferred its IM token take it (account_im_token.go).
	imTokenGrants imTokenGrantStore
	// imURL is OpenIM's API, for the calls imApiCaller does not have (account_settings.go).
	imURL string
}

// ################## ACCOUNT ##################

func (o *Api) SendVerifyCode(c *gin.Context) {
	req, err := a2r.ParseRequest[chatpb.SendVerifyCodeReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	ip, err := o.GetClientIP(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	req.Ip = ip
	resp, err := o.chatClient.SendVerifyCode(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, resp)
}

func (o *Api) VerifyCode(c *gin.Context) {
	a2r.Call(c, chatpb.ChatClient.VerifyCode, o.chatClient)
}

func (o *Api) RegisterUser(c *gin.Context) {
	req, err := a2r.ParseRequest[chatpb.RegisterUserReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	ip, err := o.GetClientIP(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	req.Ip = ip

	imToken, err := o.imApiCaller.ImAdminTokenWithDefaultAdmin(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiCtx := mctx.WithApiToken(c, imToken)
	rpcCtx := o.WithAdminUser(c)

	checkResp, err := o.chatClient.CheckUserExist(rpcCtx, &chatpb.CheckUserExistReq{User: req.User})
	if err != nil {
		log.ZDebug(rpcCtx, "Not else", errs.Unwrap(err))
		apiresp.GinError(c, err)
		return
	}
	if checkResp.IsRegistered {
		isUserNotExist, err := o.imApiCaller.AccountCheckSingle(apiCtx, checkResp.Userid)
		if err != nil {
			apiresp.GinError(c, err)
			return
		}
		// if User is  not exist in SDK server. You need delete this user and register new user again.
		if isUserNotExist {
			_, err := o.chatClient.DelUserAccount(rpcCtx, &chatpb.DelUserAccountReq{UserIDs: []string{checkResp.Userid}})
			log.ZDebug(c, "Delete Succsssss", checkResp.Userid)
			if err != nil {
				apiresp.GinError(c, err)
				return
			}
		}
	}

	respRegisterUser, err := o.chatClient.RegisterUser(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	userInfo := &sdkws.UserInfo{
		UserID:     respRegisterUser.UserID,
		Nickname:   req.User.Nickname,
		FaceURL:    req.User.FaceURL,
		CreateTime: time.Now().UnixMilli(),
	}
	err = o.imApiCaller.RegisterUser(apiCtx, []*sdkws.UserInfo{userInfo})
	if err != nil {
		apiresp.GinError(c, err)
		return
	}

	if resp, err := o.adminClient.FindDefaultFriend(rpcCtx, &admin.FindDefaultFriendReq{}); err == nil {
		_ = o.imApiCaller.ImportFriend(apiCtx, respRegisterUser.UserID, resp.UserIDs)
	}
	if resp, err := o.adminClient.FindDefaultGroup(rpcCtx, &admin.FindDefaultGroupReq{}); err == nil {
		_ = o.imApiCaller.InviteToGroup(apiCtx, respRegisterUser.UserID, resp.GroupIDs)
	}
	var resp apistruct.UserRegisterResp
	if req.AutoLogin {
		resp.ImToken, err = o.imApiCaller.GetUserToken(apiCtx, respRegisterUser.UserID, req.Platform)
		if err != nil {
			apiresp.GinError(c, err)
			return
		}
	}
	resp.ChatToken = respRegisterUser.ChatToken
	resp.UserID = respRegisterUser.UserID
	apiresp.GinSuccess(c, &resp)
}

func (o *Api) Login(c *gin.Context) {
	deferIM, err := loginDefersIM(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	req, err := a2r.ParseRequest[chatpb.LoginReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	ip, err := o.GetClientIP(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	req.Ip = ip
	resp, err := o.chatClient.Login(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	// A pending sign-in never gets its IM token here, whatever it asked: only after approval.
	if deferIM || resp.ApprovalRequired {
		if err := o.grantIMToken(c, resp.UserID, req.Platform, resp.ChatToken); err != nil {
			apiresp.GinError(c, err)
			return
		}
		apiresp.GinSuccess(c, &apistruct.LoginResp{UserID: resp.UserID, ChatToken: resp.ChatToken, DeletionCanceled: resp.DeletionCanceled, ApprovalRequired: resp.ApprovalRequired})
		return
	}
	imToken, err := o.userIMToken(c, resp.UserID, req.Platform)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, &apistruct.LoginResp{
		ImToken:          imToken,
		UserID:           resp.UserID,
		ChatToken:        resp.ChatToken,
		DeletionCanceled: resp.DeletionCanceled,
	})
}

func (o *Api) ResetPassword(c *gin.Context) {
	a2r.Call(c, chatpb.ChatClient.ResetPassword, o.chatClient)
}

func (o *Api) ChangePassword(c *gin.Context) {
	req, err := a2r.ParseRequest[chatpb.ChangePasswordReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	resp, err := o.chatClient.ChangePassword(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}

	imToken, err := o.imApiCaller.ImAdminTokenWithDefaultAdmin(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	err = o.imApiCaller.ForceOffLine(mctx.WithApiToken(c, imToken), req.UserID)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, resp)
}

// ################## USER ##################

func (o *Api) UpdateUserInfo(c *gin.Context) {
	req, err := a2r.ParseRequest[chatpb.UpdateUserInfoReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	respUpdate, err := o.chatClient.UpdateUserInfo(c, req)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	// OpenIM keeps only the name and avatar; a change to anything else stays here.
	if req.Nickname == nil && req.FaceURL == nil {
		apiresp.GinSuccess(c, apistruct.UpdateUserInfoResp{})
		return
	}

	var imToken string
	imToken, err = o.imApiCaller.ImAdminTokenWithDefaultAdmin(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	var (
		nickName string
		faceURL  string
	)
	if req.Nickname != nil {
		nickName = req.Nickname.Value
	} else {
		nickName = respUpdate.NickName
	}
	if req.FaceURL != nil {
		faceURL = req.FaceURL.Value
	} else {
		faceURL = respUpdate.FaceUrl
	}
	err = o.imApiCaller.UpdateUserInfo(mctx.WithApiToken(c, imToken), req.UserID, nickName, faceURL)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, apistruct.UpdateUserInfoResp{})
}

type selfProfileResponse struct {
	UserID string `json:"userID"`
	Email  string `json:"email"`
	// The profile and privacy settings the app's settings pages show and change.
	Gender           int32  `json:"gender"`
	Birth            int64  `json:"birth"`
	Bio              string `json:"bio"`
	BirthVisibility  int32  `json:"birthVisibility"`
	AllowAddFriend   int32  `json:"allowAddFriend"`
	AllowCall        int32  `json:"allowCall"`
	AllowGroupInvite int32  `json:"allowGroupInvite"`
	AllowLastSeen    int32  `json:"allowLastSeen"`
	AutoDelete       int32  `json:"autoDelete"`
	TwoStep          bool   `json:"twoStep"`
}

// FindSelfProfile reads only the authenticated user's profile. The actor ID is
// taken from the verified token context; request bodies cannot select another user.
func (o *Api) FindSelfProfile(c *gin.Context) {
	actor, _, err := mctx.Check(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	resp, err := o.chatClient.FindUserFullInfo(c, &chatpb.FindUserFullInfoReq{UserIDs: []string{actor}})
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	result := selfProfileResponse{UserID: actor}
	for _, user := range resp.Users {
		if user != nil && user.UserID == actor {
			result.Email = user.Email
			result.Gender = user.Gender
			result.Birth = user.Birth
			result.Bio = user.Bio
			result.BirthVisibility = user.BirthVisibility
			result.AllowAddFriend = user.AllowAddFriend
			result.AllowCall = user.AllowCall
			result.AllowGroupInvite = user.AllowGroupInvite
			result.AllowLastSeen = user.AllowLastSeen
			result.AutoDelete = user.AutoDelete
			result.TwoStep = user.TwoStep
			break
		}
	}
	apiresp.GinSuccess(c, result)
}

func (o *Api) GetTokenForVideoMeeting(c *gin.Context) {
	a2r.Call(c, chatpb.ChatClient.GetTokenForVideoMeeting, o.chatClient)
}

// ################## APPLET ##################

func (o *Api) FindApplet(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.FindApplet, o.adminClient)
}

// ################## CONFIG ##################

func (o *Api) GetClientConfig(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.GetClientConfig, o.adminClient)
}

// ################## CALLBACK ##################

func (o *Api) OpenIMCallback(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	req := &chatpb.OpenIMCallbackReq{
		Command: c.Query(constantpb.CallbackCommand),
		Body:    string(body),
	}
	if _, err := o.chatClient.OpenIMCallback(c, req); err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, nil)
}

func (o *Api) SearchFriend(c *gin.Context) {
	req, err := a2r.ParseRequest[struct {
		UserID string `json:"userID"`
		chatpb.SearchUserInfoReq
	}](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	viewer, userType, err := mctx.Check(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	// Only the admin panel may look at someone else's friends; a user always searches their own.
	if userType != constant.AdminUser || req.UserID == "" {
		req.UserID = viewer
	}
	imToken, err := o.imApiCaller.ImAdminTokenWithDefaultAdmin(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	userIDs, err := o.imApiCaller.FriendUserIDs(mctx.WithApiToken(c, imToken), req.UserID)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if len(userIDs) == 0 {
		apiresp.GinSuccess(c, &chatpb.SearchUserInfoResp{})
		return
	}
	req.SearchUserInfoReq.UserIDs = userIDs
	resp, err := o.chatClient.SearchUserInfo(c, &req.SearchUserInfoReq)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, resp)
}

func (o *Api) LatestApplicationVersion(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.LatestApplicationVersion, o.adminClient)
}

func (o *Api) PageApplicationVersion(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.PageApplicationVersion, o.adminClient)
}

func (o *Api) E2EEDeviceFind(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEDeviceFind, o.chatClient)
}

// E2EESessionApprove approves the caller's own pending sign-in: the token it names is the one
// this request carries, never one from the body.
func (o *Api) E2EESessionApprove(c *gin.Context) {
	req, err := a2r.ParseRequestNotCheck[chatpb.E2EESessionApproveReq](c)
	if err != nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(err))
		return
	}
	req.Token = c.GetHeader("token")
	if err := req.Check(); err != nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(err))
		return
	}
	resp, err := o.chatClient.E2EESessionApprove(c, req)
	if err != nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(err))
		return
	}
	apiresp.GinSuccess(c, e2eeJSONResponse(resp))
}

func (o *Api) E2EEDeviceRegister(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEDeviceRegister, o.chatClient)
}

func (o *Api) E2EEDeviceRevoke(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEDeviceRevoke, o.chatClient)
}

func (o *Api) E2EEKeyAccountSet(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEKeyAccountSet, o.chatClient)
}

func (o *Api) E2EEAccountReset(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEAccountReset, o.chatClient)
}

func (o *Api) E2EEKeyAccountGet(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEKeyAccountGet, o.chatClient)
}

func (o *Api) E2EEKeyAccountPublic(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEKeyAccountPublic, o.chatClient)
}

func (o *Api) E2EEKeyGroupPut(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEKeyGroupPut, o.chatClient)
}

func (o *Api) E2EEKeyGroupAdd(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEKeyGroupAdd, o.chatClient)
}

func (o *Api) E2EEKeyGroupList(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEKeyGroupList, o.chatClient)
}

func (o *Api) E2EEKeyGroupState(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEKeyGroupState, o.chatClient)
}

func (o *Api) E2EEReportSubmit(c *gin.Context) {
	e2eeCall(c, chatpb.ChatClient.E2EEReportSubmit, o.chatClient)
}
