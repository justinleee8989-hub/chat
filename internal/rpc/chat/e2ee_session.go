package chat

import (
	"context"
	"crypto/sha256"

	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/openimsdk/tools/mcontext"

	"github.com/openimsdk/chat/pkg/common/constant"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	constantpb "github.com/openimsdk/protocol/constant"
)

// signInNeedsApproval says whether a sign-in must wait for one of the account's devices: the
// account has an encryption account, so its keys are on devices the password does not reach.
// An account without one (a new account) signs in as before and creates its keys afterwards.
func (o *chatSvr) signInNeedsApproval(ctx context.Context, userID string) (bool, error) {
	accounts, err := o.e2ee.FindPublicAccounts(ctx, []string{userID})
	if err != nil {
		return false, err
	}
	return len(accounts) > 0, nil
}

// E2EESessionApprove lets a pending sign-in in. A registered, active device of the account whose
// certificate the current signing key made signs the sign-in, named by its chat token's SHA-256,
// with its device signing key. A device comes to be registered only through an existing device's
// approval, the recovery code or an account reset (each one beyond the password), and the
// signature ties it to this sign-in: a public certificate copied from the directory does not do.
func (o *chatSvr) E2EESessionApprove(ctx context.Context, req *chatpb.E2EESessionApproveReq) (*chatpb.E2EESessionApproveResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	if o.tokens == nil {
		return nil, errs.New("chat token states unavailable")
	}
	states, err := o.tokens.GetTokensWithoutError(ctx, userID)
	if err != nil {
		return nil, err
	}
	state, ok := states[req.Token]
	switch {
	case !ok:
		return nil, errs.ErrNoPermission.WrapMsg("sign-in not found")
	case state == constantpb.NormalToken:
		return &chatpb.E2EESessionApproveResp{}, nil
	case state != constant.PendingChatToken:
		return nil, errs.ErrNoPermission.WrapMsg("sign-in cannot be approved")
	}
	if err := o.e2ee.CheckActiveDevice(ctx, userID, req.DeviceID); err != nil {
		return nil, err
	}
	account, err := o.encryptionAccountSnapshot(ctx, userID)
	if err != nil {
		return nil, err
	}
	devices, err := o.e2ee.FindDevices(ctx, []string{userID})
	if err != nil {
		return nil, err
	}
	var device *chatdb.E2EEDevice
	for i := range devices {
		if devices[i].DeviceID == req.DeviceID && devices[i].Status == chatdb.E2EEDeviceActive {
			device = &devices[i]
		}
	}
	if device == nil {
		return nil, errs.ErrNoPermission.WrapMsg("device not active")
	}
	if err := chatpb.VerifyE2EEDeviceCertificate(account.SSKPublicKey, device.Certificate, userID, device.DeviceID,
		device.DSKPublicKey, device.EncryptionPublicKey, device.CreatedAt.UnixMilli()); err != nil {
		return nil, errs.ErrNoPermission.WrapMsg("device not certified by the current signing key")
	}
	if err := chatpb.VerifyE2EESessionApproval(device.DSKPublicKey, req.Signature, userID, req.DeviceID, sha256.Sum256([]byte(req.Token))); err != nil {
		log.ZWarn(ctx, "E2EE session approval refused", eerrs.RedactE2EEError(err), "userID", userID, "deviceID", req.DeviceID)
		return nil, err
	}
	approved, err := o.tokens.ApproveToken(ctx, userID, req.Token, constant.PendingChatToken, constantpb.NormalToken)
	if err != nil {
		return nil, err
	}
	if !approved {
		return nil, errs.ErrNoPermission.WrapMsg("sign-in ended")
	}
	log.ZInfo(ctx, "E2EE sign-in approved", "userID", userID, "deviceID", req.DeviceID, "operationID", mcontext.GetOperationID(ctx))
	canceled, err := o.pendingDeletion(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &chatpb.E2EESessionApproveResp{DeletionCanceled: canceled}, nil
}
