package chat

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/protocol/conversation"
	"github.com/openimsdk/protocol/group"
	"github.com/openimsdk/protocol/msggateway"
	"github.com/openimsdk/protocol/wrapperspb"
	"github.com/openimsdk/tools/a2r"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/openimsdk/tools/utils/datautil"

	chatconstant "github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
)

// 最后在线时间, 两步验证 and 自动删除消息.
//
// OpenIM tells this service when a user comes online or goes offline (its afterUserOnline and
// afterUserOffline webhooks, which also repeat while a user stays online); the time is kept as the
// user's last seen. Who sees it exactly follows the user's 最后在线时间 setting; anyone else sees
// only roughly how long ago, and a user who shows it to no one sees no one else's either.

const (
	afterUserOnlineCommand  = "callbackAfterUserOnlineCommand"
	afterUserOfflineCommand = "callbackAfterUserOfflineCommand"
	presenceActor           = "chat-presence"
	lastSeenMaxUsers        = 100
	// Group roles that may change the group's auto-delete time.
	groupOwnerRole = 100
	groupAdminRole = 60
)

var (
	setConversations = imapi.NewApiCaller[conversation.SetConversationsReq, conversation.SetConversationsResp]("/conversation/set_conversations")
	groupMemberIDs   = imapi.NewApiCaller[group.GetGroupMemberUserIDsReq, group.GetGroupMemberUserIDsResp]("/group/get_group_member_user_id")
	groupMembersInfo = imapi.NewApiCaller[group.GetGroupMembersInfoReq, group.GetGroupMembersInfoResp]("/group/get_group_members_info")
	getConversation  = imapi.NewApiCaller[conversation.GetConversationReq, conversation.GetConversationResp]("/conversation/get_conversation")
)

type userStatusWebhook struct {
	UserID string `json:"userID"`
	Seq    int64  `json:"seq"`
}

// presenceWebhook keeps the time of an online or offline webhook as the user's last seen.
func (o *Api) presenceWebhook(c *gin.Context, command string) (handled bool) {
	if command != afterUserOnlineCommand && command != afterUserOfflineCommand {
		return false
	}
	var req userStatusWebhook
	if c.ShouldBindJSON(&req) == nil && req.UserID != "" {
		now := time.Now().UnixMilli()
		at := req.Seq
		if at <= 0 || at > now+time.Minute.Milliseconds() {
			at = now
		}
		go func() {
			ctx, cancel := context.WithTimeout(mctx.WithAdminUser(rtcOperationContext(context.Background()), presenceActor), 10*time.Second)
			defer cancel()
			if _, err := o.chatClient.SetLastSeen(ctx, &chatpb.SetLastSeenReq{UserID: req.UserID, Time: at}); err != nil {
				log.ZWarn(ctx, "last seen not kept", err, "userID", req.UserID)
			}
		}()
	}
	c.JSON(http.StatusOK, gin.H{"actionCode": 0, "errCode": 0, "errMsg": "", "errDlt": "", "nextCode": 0})
	return true
}

type lastSeenReq struct {
	UserIDs []string `json:"userIDs"`
}

// lastSeenItem is one user as the viewer may see them: online and the exact time, or only a
// rough Recently ("recently", "week", "month" or "long").
type lastSeenItem struct {
	UserID   string `json:"userID"`
	Online   bool   `json:"online"`
	LastSeen int64  `json:"lastSeen"`
	Recently string `json:"recently,omitempty"`
}

// roughlySeen is how long ago, said without the time.
func roughlySeen(seen int64, now time.Time) string {
	if seen <= 0 {
		return "long"
	}
	switch ago := now.Sub(time.UnixMilli(seen)); {
	case ago <= 3*24*time.Hour:
		return "recently"
	case ago <= 7*24*time.Hour:
		return "week"
	case ago <= 30*24*time.Hour:
		return "month"
	default:
		return "long"
	}
}

func uniqueIDs(ids []string, extra string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids)+1)
	for _, id := range append(ids, extra) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// LastSeen answers when users were last online, as far as the viewer may see.
func (o *Api) LastSeen(c *gin.Context) {
	actor, _, err := mctx.Check(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	req, err := a2r.ParseRequest[lastSeenReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if len(req.UserIDs) == 0 || len(req.UserIDs) > lastSeenMaxUsers {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("1 to 100 userIDs"))
		return
	}
	ids := uniqueIDs(req.UserIDs, actor)
	found, err := o.chatClient.FindLastSeen(mctx.WithAdminUser(c, presenceActor), &chatpb.FindLastSeenReq{UserIDs: ids})
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	byID := map[string]*chatpb.LastSeen{}
	for _, user := range found.Users {
		byID[user.UserID] = user
	}
	online := map[string]bool{}
	if ctx, err := o.imAdmin(c); err == nil {
		if status, err := usersOnlineStatus.Call(ctx, o.imURL, &msggateway.GetUsersOnlineStatusReq{UserIDs: ids}); err == nil {
			for _, result := range *status {
				online[result.UserID] = len(result.DetailPlatformStatus) > 0
			}
		} else {
			log.ZWarn(c, "last seen: online status unavailable", err)
		}
	}
	rules := o.privacyRules()
	ctx := rtcOperationContext(c)
	viewerHides := byID[actor] != nil && byID[actor].AllowLastSeen == chatconstant.AudienceNobody
	now := time.Now()
	result := make([]lastSeenItem, 0, len(req.UserIDs))
	for _, id := range uniqueIDs(req.UserIDs, "") {
		user := byID[id]
		if user == nil {
			continue
		}
		visible := id == actor
		if !visible && !viewerHides {
			if visible, err = rules.admits(ctx, id, actor, user.AllowLastSeen); err != nil {
				apiresp.GinError(c, err)
				return
			}
		}
		if visible {
			result = append(result, lastSeenItem{UserID: id, Online: online[id], LastSeen: user.LastSeen})
			continue
		}
		seen := user.LastSeen
		if online[id] {
			seen = now.UnixMilli()
		}
		result = append(result, lastSeenItem{UserID: id, Recently: roughlySeen(seen, now)})
	}
	apiresp.GinSuccess(c, gin.H{"users": result})
}

func (o *Api) SetTwoStep(c *gin.Context) {
	a2r.Call(c, chatpb.ChatClient.SetTwoStep, o.chatClient)
}

func (o *Api) DisableTwoStep(c *gin.Context) {
	a2r.Call(c, chatpb.ChatClient.DisableTwoStep, o.chatClient)
}

type autoDeleteReq struct {
	ConversationID string `json:"conversationID"`
	Seconds        int32  `json:"seconds"`
}

// singlePeer is the other user of a one-to-one conversation of actor's ("si_" and the two user
// IDs in order, joined by "_"), or "" when it is not one.
func singlePeer(conversationID, actor string) string {
	rest, ok := strings.CutPrefix(conversationID, "si_")
	if !ok || actor == "" {
		return ""
	}
	var peer string
	if after, ok := strings.CutPrefix(rest, actor+"_"); ok {
		peer = after
	} else if before, ok := strings.CutSuffix(rest, "_"+actor); ok {
		peer = before
	}
	if peer == "" {
		return ""
	}
	pair := []string{actor, peer}
	sort.Strings(pair)
	if "si_"+pair[0]+"_"+pair[1] != conversationID {
		return ""
	}
	return peer
}

// SetAutoDelete sets a conversation's auto-delete time for everyone in it: both users of a
// one-to-one chat the user already has, every member of a group (only its owner or an admin
// may). The app then sends the notice that says so, as an ordinary message.
func (o *Api) SetAutoDelete(c *gin.Context) {
	actor, _, err := mctx.Check(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	req, err := a2r.ParseRequest[autoDeleteReq](c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if !chatconstant.ValidAutoDelete(req.Seconds) {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("invalid seconds"))
		return
	}
	ctx, err := o.imAdmin(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	setting := func(conv *conversation.ConversationReq) *conversation.ConversationReq {
		conv.IsMsgDestruct = wrapperspb.Bool(req.Seconds > 0)
		conv.MsgDestructTime = wrapperspb.Int64(int64(req.Seconds))
		return conv
	}
	if peer := singlePeer(req.ConversationID, actor); peer != "" {
		own, err := getConversation.Call(ctx, o.imURL, &conversation.GetConversationReq{OwnerUserID: actor, ConversationID: req.ConversationID})
		if err != nil || own.Conversation == nil || own.Conversation.UserID != peer {
			apiresp.GinError(c, errs.ErrNoPermission.WrapMsg("not a conversation of the user"))
			return
		}
		for _, pair := range [][2]string{{actor, peer}, {peer, actor}} {
			conv := setting(&conversation.ConversationReq{ConversationID: req.ConversationID, ConversationType: constant.SingleChatType, UserID: pair[1]})
			if _, err := setConversations.Call(ctx, o.imURL, &conversation.SetConversationsReq{UserIDs: []string{pair[0]}, Conversation: conv}); err != nil {
				apiresp.GinError(c, err)
				return
			}
		}
	} else if groupID, ok := strings.CutPrefix(req.ConversationID, "sg_"); ok && groupID != "" {
		members, err := groupMembersInfo.Call(ctx, o.imURL, &group.GetGroupMembersInfoReq{GroupID: groupID, UserIDs: []string{actor}})
		if err != nil {
			apiresp.GinError(c, err)
			return
		}
		if len(members.Members) == 0 || members.Members[0].RoleLevel != groupOwnerRole && members.Members[0].RoleLevel != groupAdminRole {
			apiresp.GinError(c, errs.ErrNoPermission.WrapMsg("only the group owner or an admin"))
			return
		}
		ids, err := groupMemberIDs.Call(ctx, o.imURL, &group.GetGroupMemberUserIDsReq{GroupID: groupID})
		if err != nil {
			apiresp.GinError(c, err)
			return
		}
		conv := setting(&conversation.ConversationReq{ConversationID: req.ConversationID, ConversationType: constant.ReadGroupChatType, GroupID: groupID})
		if _, err := setConversations.Call(ctx, o.imURL, &conversation.SetConversationsReq{UserIDs: ids.UserIDs, Conversation: conv}); err != nil {
			apiresp.GinError(c, err)
			return
		}
		// Someone who joined while this ran may have been given the old time; anyone joining from
		// now on is given the new one.
		later, err := groupMemberIDs.Call(ctx, o.imURL, &group.GetGroupMemberUserIDsReq{GroupID: groupID})
		if err != nil {
			apiresp.GinError(c, err)
			return
		}
		if joined := datautil.SliceSub(later.UserIDs, ids.UserIDs); len(joined) > 0 {
			if _, err := setConversations.Call(ctx, o.imURL, &conversation.SetConversationsReq{UserIDs: joined, Conversation: conv}); err != nil {
				apiresp.GinError(c, err)
				return
			}
		}
	} else {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("not a conversation of the user"))
		return
	}
	apiresp.GinSuccess(c, nil)
}
