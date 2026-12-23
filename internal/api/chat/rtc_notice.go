package chat

import (
	"context"
	"encoding/json"

	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/common/rtcauthority"
	"github.com/openimsdk/protocol/group"
	"github.com/openimsdk/tools/log"
)

// rtcCallNotificationKey is the business notification the app reads as "ask the
// authority about this call now" (rtcauthority.CallNotice).
const rtcCallNotificationKey = "rtc_call"

var rtcGroupMemberIDs = imapi.NewApiCaller[group.GetGroupMemberUserIDsReq, group.GetGroupMemberUserIDsResp]("/group/get_group_member_user_id")

// ringingPush is the offline push of a one-to-one call ringing: the callee's iPhone
// in the background says "a call is coming in" (in its own language, from "kind"),
// and lists the call once opened. No caller, room or text in it.
var ringingPush = &offlinePushInfo{Title: "XIM", Desc: "XIM", Ex: `{"kind":"call"}`, IOSPushSound: "default"}

// rtcNoticeRequests are the notifications for notice: one per user it goes to.
// Online only, but for a one-to-one call ringing (ringingPush): a device that is not
// connected lists its calls when it comes back.
func rtcNoticeRequests(notice rtcauthority.CallNotice, users []string, sender string) ([]businessNotificationReq, error) {
	data, err := json.Marshal(notice)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var requests []businessNotificationReq
	for _, id := range users {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		request := businessNotificationReq{Key: rtcCallNotificationKey, Data: string(data), SendUserID: sender, RecvUserID: id, ReliabilityLevel: 1}
		if notice.Status == "ringing" && notice.GroupID == "" {
			request.OfflinePushInfo = ringingPush
		}
		requests = append(requests, request)
	}
	return requests, nil
}

func (o *Api) sendRTCNotice(ctx context.Context, imURL string, notice rtcauthority.CallNotice) error {
	ctx = rtcOperationContext(ctx)
	token, err := o.imApiCaller.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return err
	}
	ctx = mctx.WithApiToken(ctx, token)
	users := notice.Users
	if notice.GroupID != "" {
		members, err := rtcGroupMemberIDs.Call(ctx, imURL, &group.GetGroupMemberUserIDsReq{GroupID: notice.GroupID})
		if err != nil {
			return err
		}
		users = members.UserIDs
	}
	requests, err := rtcNoticeRequests(notice, users, o.ImUserID)
	if err != nil {
		return err
	}
	var firstErr error
	for i := range requests {
		if _, err := imapi.NewApiCaller[businessNotificationReq, businessNotificationResp]("/msg/send_business_notification").Call(ctx, imURL, &requests[i]); err != nil {
			log.ZWarn(ctx, "rtc call notice not sent", err, "room", notice.Room, "status", notice.Status, "recvUserID", requests[i].RecvUserID)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}
