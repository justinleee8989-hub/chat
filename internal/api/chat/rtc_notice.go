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

// callRingtone is the app's notification sound for a call (bundled in the iOS app, 28 s).
const callRingtone = "xim_ring.caf"

// callPushEx is a call push's ex. It mirrors open-im-server's apns.Ex (internal/push/offlinepush/
// apns/push.go), which reads kind, room and outcome; the app (xim-call-kit CallCenter.swift) reads
// all of it. The room is a random ID; the caller's user ID (no name or text) passes through the IM
// server untouched and lets the system's call screen name them, from the names the app keeps on
// the device.
type callPushEx struct {
	Kind    string `json:"kind"`
	Room    string `json:"room"`
	Outcome string `json:"outcome,omitempty"`
	Caller  string `json:"caller,omitempty"`
}

// ringOutcomes is how a call that rang ended, for its callee; any other ending is missed.
var ringOutcomes = map[string]string{"accepted": "answered", "rejected": "declined"}

// callPush is the offline push of notice for its callee, nil for none. A one-to-one call
// ringing rings the callee's iPhone in the background, with 接听 / 拒接 (in its own
// language, from "kind"); once it stops ringing, a silent push replaces that one (same room)
// and says how it ended.
func callPush(notice rtcauthority.CallNotice, user string) *offlinePushInfo {
	if notice.GroupID != "" || user == "" || user != notice.Callee {
		return nil
	}
	ex := callPushEx{Kind: "call", Room: notice.Room}
	sound := callRingtone
	switch {
	case notice.Status == "ringing":
		ex.Caller = notice.Caller
	case notice.Rang:
		ex.Kind, sound = "callEnded", ""
		ex.Outcome = ringOutcomes[notice.Status]
		if ex.Outcome == "" {
			ex.Outcome = "missed"
		}
	default:
		return nil
	}
	// Plain strings only: marshalling cannot fail.
	data, _ := json.Marshal(ex)
	return &offlinePushInfo{Title: "XIM", Desc: "XIM", Ex: string(data), IOSPushSound: sound}
}

// rtcNoticeRequests are the notifications for notice: one per user it goes to.
// Online only, but for a one-to-one call's callee while it rings and once it stops
// (callPush): a device that is not connected lists its calls when it comes back.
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
		request := businessNotificationReq{Key: rtcCallNotificationKey, Data: string(data), SendUserID: sender, RecvUserID: id, ReliabilityLevel: 1,
			OfflinePushInfo: callPush(notice, id)}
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
