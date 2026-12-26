package chat

import (
	"context"

	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/protocol/relation"
)

var (
	// OpenIM's API has no /friend/is_black: the peer's blacklist, asked for this one user.
	peerBlacksCaller = imapi.NewApiCaller[relation.GetSpecifiedBlacksReq, relation.GetSpecifiedBlacksResp]("/friend/get_specified_blacks")
	isFriendCaller   = imapi.NewApiCaller[relation.IsFriendReq, relation.IsFriendResp]("/friend/is_friend")
)

// checkMessageExtrasPeer refuses a change to a single-chat message when the peer blocked the user
// (1302) or the user is not the peer's friend (1303), the codes OpenIM gives for a message. ctx
// carries the admin token.
func checkMessageExtrasPeer(ctx context.Context, imURL, user, peer string) error {
	return peerAccepts(ctx, user, peer,
		func(ctx context.Context) (bool, error) {
			resp, err := peerBlacksCaller.Call(ctx, imURL, &relation.GetSpecifiedBlacksReq{OwnerUserID: peer, UserIDList: []string{user}})
			if err != nil {
				return false, err
			}
			for _, black := range resp.Blacks {
				if black != nil && black.OwnerUserID == peer && black.BlackUserInfo != nil && black.BlackUserInfo.UserID == user {
					return true, nil
				}
			}
			return false, nil
		},
		func(ctx context.Context) (bool, error) {
			resp, err := isFriendCaller.Call(ctx, imURL, &relation.IsFriendReq{UserID1: user, UserID2: peer})
			if err != nil {
				return false, err
			}
			return resp.InUser2Friends, nil
		})
}

func peerAccepts(ctx context.Context, user, peer string, blockedByPeer, inPeersFriends func(context.Context) (bool, error)) error {
	blocked, err := blockedByPeer(ctx)
	if err != nil {
		return err
	}
	if blocked {
		return eerrs.ErrBlockedByPeer.WrapMsg("blocked by the peer")
	}
	friend, err := inPeersFriends(ctx)
	if err != nil {
		return err
	}
	if !friend {
		return eerrs.ErrNotPeersFriend.WrapMsg("not the peer's friend")
	}
	return nil
}
