package chat

import (
	"context"

	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/protocol/constant"
)

// Pairing is a relay: it goes to the account's online devices, and the API keeps
// what is addressed to one device for a few minutes for a device that is not on
// OpenIM yet (internal/api/chat/e2ee_pair_inbox.go). No account secret is kept;
// the recipient still authenticates the one-time HPKE response natively.
func (o *chatSvr) E2EEDevicePair(ctx context.Context, req *chatpb.E2EEDevicePairReq) (*chatpb.E2EEDevicePairResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	if err := o.e2ee.TouchActiveDevice(ctx, userID, req.DeviceID); err != nil {
		return nil, err
	}
	// The approval carries the account secrets at the current AEK version (group-key design
	// §6.2); one made before a rotation would hand over a retired key, so it is refused.
	account, err := o.groupKeys.AccountKey(ctx, userID)
	if err != nil {
		return nil, err
	}
	if account == nil || len(account.AEKs) == 0 || account.AEKs[len(account.AEKs)-1].Version != req.KeyVersion {
		return nil, eerrs.ErrKeyVersionStale
	}
	if err := o.e2eeIM.sendPairing(ctx, userID, req); err != nil {
		return nil, err
	}
	return &chatpb.E2EEDevicePairResp{}, nil
}

func (im e2eeOpenIM) sendPairing(ctx context.Context, userID string, req *chatpb.E2EEDevicePairReq) error {
	ctx = imapi.WithRedactedLogs(ctx)
	token, err := im.api.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return err
	}
	payload, err := req.NoticeData(userID)
	if err != nil {
		return err
	}
	_, err = imapi.NewApiCaller[e2eeNotice, struct{}]("/msg/send_business_notification").Call(mctx.WithApiToken(ctx, token), im.url, &e2eeNotice{
		Key: chatpb.E2EEPairNoticeKey, Data: string(payload), SendUserID: im.admin, RecvUserID: userID, ReliabilityLevel: constant.UnreliableNotification,
	})
	return err
}

// E2EEDevicePairSignal relays one pairing handshake message between devices of
// the same account (and, like an approval, into the recipient's pairing inbox).
// Only a registered, active device may answer an offer or close one; the devices
// verify the request and the check code themselves.
func (o *chatSvr) E2EEDevicePairSignal(ctx context.Context, req *chatpb.E2EEDevicePairSignalReq) (*chatpb.E2EEDevicePairSignalResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	if req.Kind == "nonce" || req.Kind == "close" {
		if err := o.e2ee.TouchActiveDevice(ctx, userID, req.DeviceID); err != nil {
			return nil, err
		}
	}
	if err := o.e2eeIM.sendPairingSignal(ctx, userID, req); err != nil {
		return nil, err
	}
	return &chatpb.E2EEDevicePairSignalResp{}, nil
}

func (im e2eeOpenIM) sendPairingSignal(ctx context.Context, userID string, req *chatpb.E2EEDevicePairSignalReq) error {
	ctx = imapi.WithRedactedLogs(ctx)
	token, err := im.api.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return err
	}
	payload, err := req.NoticeData(userID)
	if err != nil {
		return err
	}
	_, err = imapi.NewApiCaller[e2eeNotice, struct{}]("/msg/send_business_notification").Call(mctx.WithApiToken(ctx, token), im.url, &e2eeNotice{
		Key: chatpb.E2EEPairSignalNoticeKey, Data: string(payload), SendUserID: im.admin, RecvUserID: userID, ReliabilityLevel: constant.UnreliableNotification,
	})
	return err
}
