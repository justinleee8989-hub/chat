package chat

import (
	"context"
	"encoding/json"

	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/protocol/constant"
)

// Pairing is an online-only relay. No handshake or account secret is persisted,
// and the recipient still authenticates the one-time HPKE response natively.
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
	payload, err := json.Marshal(struct {
		UserID     string `json:"userID"`
		DeviceID   string `json:"deviceID"`
		RequestID  string `json:"requestID"`
		Envelope   []byte `json:"envelope"`
		KeyVersion int64  `json:"keyVersion"`
	}{userID, req.RecipientDeviceID, req.RequestID, req.Envelope, req.KeyVersion})
	if err != nil {
		return err
	}
	_, err = imapi.NewApiCaller[e2eeNotice, struct{}]("/msg/send_business_notification").Call(mctx.WithApiToken(ctx, token), im.url, &e2eeNotice{
		Key: "xim.e2ee.pair", Data: string(payload), SendUserID: im.admin, RecvUserID: userID, ReliabilityLevel: constant.UnreliableNotification,
	})
	return err
}

// E2EEDevicePairSignal relays one pairing handshake message between devices of
// the same account. Nothing is stored. Only a registered, active device may
// answer an offer; the devices verify the request and the check code themselves.
func (o *chatSvr) E2EEDevicePairSignal(ctx context.Context, req *chatpb.E2EEDevicePairSignalReq) (*chatpb.E2EEDevicePairSignalResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	if req.Kind == "nonce" {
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
	payload, err := json.Marshal(struct {
		UserID     string `json:"userID"`
		DeviceID   string `json:"deviceID"`
		ToDeviceID string `json:"toDeviceID"`
		SessionID  string `json:"sessionID"`
		Kind       string `json:"kind"`
		Payload    []byte `json:"payload"`
	}{userID, req.DeviceID, req.ToDeviceID, req.SessionID, req.Kind, req.Payload})
	if err != nil {
		return err
	}
	_, err = imapi.NewApiCaller[e2eeNotice, struct{}]("/msg/send_business_notification").Call(mctx.WithApiToken(ctx, token), im.url, &e2eeNotice{
		Key: "xim.e2ee.pair.signal", Data: string(payload), SendUserID: im.admin, RecvUserID: userID, ReliabilityLevel: constant.UnreliableNotification,
	})
	return err
}
