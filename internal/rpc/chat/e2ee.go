package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/protocol/conversation"
	"github.com/openimsdk/protocol/group"
	"github.com/openimsdk/protocol/sdkws"
	"github.com/openimsdk/tools/errs"
)

// Preserve the public permission code while distinguishing a complete roster
// that excludes the actor from a missing or malformed upstream response.
var errE2EENotMember = fmt.Errorf("E2EE actor is not a conversation member: %w", errs.ErrNoPermission)

type e2eeOpenIM struct {
	api   imapi.CallerInterface
	url   string
	admin string
}

func (im e2eeOpenIM) members(ctx context.Context, actor, conversationID string) (map[string]bool, error) {
	ctx = imapi.WithRedactedLogs(ctx)
	token, err := im.api.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return nil, eerrs.ErrRetryLater
	}
	ctx = mctx.WithApiToken(ctx, token)
	if gid, ok := strings.CutPrefix(conversationID, "sg_"); ok && gid != "" {
		info, err := im.api.FindGroupInfo(ctx, []string{gid})
		if err != nil {
			return nil, eerrs.ErrRetryLater
		}
		if len(info) != 1 || info[0] == nil || info[0].GroupID != gid {
			return nil, errs.ErrNoPermission
		}
		// Only an explicit, matching authoritative record says the group is gone.
		// Missing records and membership failures are not proof of dissolution.
		if info[0].Status == constant.GroupStatusDismissed {
			return nil, eerrs.ErrGroupDismissed
		}
		members, err := im.groupMembers(ctx, gid)
		if err != nil {
			return nil, err
		}
		if !members[actor] {
			return nil, errE2EENotMember
		}
		return members, nil
	}
	if !strings.HasPrefix(conversationID, "si_") {
		return nil, errs.ErrNoPermission
	}
	result, err := imapi.NewApiCaller[conversation.GetConversationReq, conversation.GetConversationResp]("/conversation/get_conversation").Call(ctx, im.url,
		&conversation.GetConversationReq{OwnerUserID: actor, ConversationID: conversationID})
	if err != nil && !errors.Is(err, errs.ErrRecordNotFound) {
		return nil, eerrs.ErrRetryLater
	}
	if err == nil && result == nil {
		return nil, eerrs.ErrRetryLater
	}
	if err == nil && result.Conversation != nil {
		conv := result.Conversation
		if conv.OwnerUserID != actor || conv.ConversationID != conversationID || conv.UserID == "" || conv.GroupID != "" {
			return nil, errs.ErrNoPermission
		}
		return map[string]bool{actor: true, conv.UserID: true}, nil
	}

	// 收藏夹 is the chat with oneself: no friend row names it, and its first key
	// also precedes its first message.
	if conversationID == singleE2EEConversationID(actor, actor) {
		return map[string]bool{actor: true}, nil
	}
	// The first group key precedes the first OpenIM message. Use OpenIM's
	// friend directory to identify the peer before a conversation row exists.
	friends, err := im.api.FriendUserIDs(ctx, actor)
	if err != nil {
		return nil, eerrs.ErrRetryLater
	}
	peer := ""
	for _, friend := range friends {
		if friend == "" || friend == actor || singleE2EEConversationID(actor, friend) != conversationID {
			continue
		}
		if peer != "" && peer != friend {
			return nil, errs.ErrNoPermission
		}
		peer = friend
	}
	if peer == "" {
		return nil, errE2EENotMember
	}
	return map[string]bool{actor: true, peer: true}, nil
}

func singleE2EEConversationID(first, second string) string {
	if first > second {
		first, second = second, first
	}
	return "si_" + first + "_" + second
}

type e2eeNotice struct {
	Key              string `json:"key"`
	Data             string `json:"data"`
	SendUserID       string `json:"sendUserID"`
	RecvUserID       string `json:"recvUserID"`
	ReliabilityLevel int    `json:"reliabilityLevel"`
}

func (n e2eeNotice) Format() any {
	return map[string]any{"key": n.Key, "dataBytes": len(n.Data), "sendUserID": n.SendUserID, "recvUserID": n.RecvUserID, "reliabilityLevel": n.ReliabilityLevel}
}

// The IM caller also logs requests when simplified logging is disabled.
func (n e2eeNotice) String() string {
	encoded, _ := json.Marshal(n.Format())
	return string(encoded)
}

// groupMembers reads every member of an active group, page by page. A group larger than one
// group-key version can carry copies for cannot be encrypted.
func (im e2eeOpenIM) groupMembers(ctx context.Context, gid string) (map[string]bool, error) {
	const pageSize = 200
	members := map[string]bool{}
	var total uint32
	for page := int32(1); ; page++ {
		result, err := imapi.NewApiCaller[group.GetGroupMemberListReq, group.GetGroupMemberListResp]("/group/get_group_member_list").Call(ctx, im.url,
			&group.GetGroupMemberListReq{GroupID: gid, Pagination: &sdkws.RequestPagination{PageNumber: page, ShowNumber: pageSize}})
		if err != nil || result == nil {
			return nil, eerrs.ErrRetryLater
		}
		// An active group's empty response cannot establish that the actor left.
		// A concurrent dismissal must be confirmed by the group record on retry.
		if page == 1 {
			total = result.Total
			if total == 0 {
				return nil, eerrs.ErrRetryLater
			}
			if total > chatpb.E2EEGroupKeyMaxMembers {
				return nil, eerrs.ErrGroupTooLarge
			}
		}
		// The member count moved while paging; the caller retries with a fresh read.
		if result.Total != total {
			return nil, eerrs.ErrRetryLater
		}
		for _, member := range result.Members {
			if member == nil || member.UserID == "" || member.GroupID != gid {
				return nil, eerrs.ErrRetryLater
			}
			members[member.UserID] = true
		}
		if len(result.Members) < pageSize || len(members) >= int(total) {
			break
		}
	}
	if len(members) != int(total) {
		return nil, eerrs.ErrRetryLater
	}
	return members, nil
}

// conversations lists the user's groups and single chats with friends: every conversation that
// may already hold group keys the user should get.
func (im e2eeOpenIM) conversations(ctx context.Context, userID string) ([]string, error) {
	ctx = imapi.WithRedactedLogs(ctx)
	token, err := im.api.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return nil, eerrs.ErrRetryLater
	}
	ctx = mctx.WithApiToken(ctx, token)
	var ids []string
	const pageSize = 100
	for page := int32(1); ; page++ {
		result, err := imapi.NewApiCaller[group.GetJoinedGroupListReq, group.GetJoinedGroupListResp]("/group/get_joined_group_list").Call(ctx, im.url,
			&group.GetJoinedGroupListReq{FromUserID: userID, Pagination: &sdkws.RequestPagination{PageNumber: page, ShowNumber: pageSize}})
		if err != nil || result == nil {
			return nil, eerrs.ErrRetryLater
		}
		for _, info := range result.Groups {
			if info != nil && info.GroupID != "" {
				ids = append(ids, "sg_"+info.GroupID)
			}
		}
		if len(result.Groups) < pageSize || int(page)*pageSize >= int(result.Total) {
			break
		}
	}
	friends, err := im.api.FriendUserIDs(ctx, userID)
	if err != nil {
		return nil, eerrs.ErrRetryLater
	}
	for _, friend := range friends {
		if friend != "" && friend != userID {
			ids = append(ids, singleE2EEConversationID(userID, friend))
		}
	}
	return ids, nil
}
