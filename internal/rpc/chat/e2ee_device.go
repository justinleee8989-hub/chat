package chat

import (
	"context"
	"errors"
	"time"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
)

func (o *chatSvr) E2EEDeviceRegister(ctx context.Context, req *chatpb.E2EEDeviceRegisterReq) (*chatpb.E2EEDeviceRegisterResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	account, err := o.encryptionAccountSnapshot(ctx, userID)
	if err != nil {
		return nil, err
	}
	mutation, err := newE2EEAccountMutation(userID, chatdb.E2EEMutationRegister, req, account)
	if err != nil {
		return nil, err
	}
	done, err := acceptedE2EEMutation(account, mutation.ID)
	if err != nil {
		return nil, err
	}
	if done {
		if err := o.e2ee.CheckActiveDevice(ctx, userID, req.DeviceID); err != nil {
			return nil, err
		}
	} else {
		if err := chatpb.VerifyE2EEDeviceCertificate(account.SSKPublicKey, req.Cert, userID, req.DeviceID, req.DskPub, req.EncPub, req.IssuedAt); err != nil {
			log.ZWarn(ctx, "E2EE device certificate verification failed", eerrs.RedactE2EEError(err), "userID", userID, "deviceID", req.DeviceID)
			return nil, err
		}
		mutation.Registrations = []chatdb.E2EEDeviceRegistration{{UserID: userID, DeviceID: req.DeviceID, DSKPublicKey: req.DskPub,
			EncryptionPublicKey: req.EncPub, Certificate: req.Cert, Platform: req.Platform, CreatedAt: time.UnixMilli(req.IssuedAt).UTC(), UpdatedAt: time.Now().UTC()}}
		if err := o.e2ee.RunAccountMutation(ctx, userID, mutation); err != nil {
			return nil, err
		}
	}
	if err := o.invalidateEncryptionDirectory(ctx, userID); err != nil {
		return nil, err
	}
	return &chatpb.E2EEDeviceRegisterResp{}, nil
}

func (o *chatSvr) E2EEDeviceRevoke(ctx context.Context, req *chatpb.E2EEDeviceRevokeReq) (*chatpb.E2EEDeviceRevokeResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	account, err := o.encryptionAccountSnapshot(ctx, userID)
	if err != nil {
		return nil, err
	}
	if err := o.e2ee.CheckActiveDevice(ctx, userID, req.DeviceID); err != nil && (req.DeviceID != req.TargetDeviceID || !errors.Is(err, eerrs.ErrDeviceRevoked)) {
		return nil, err
	}
	mutation, err := newE2EEAccountMutation(userID, chatdb.E2EEMutationRevoke, req, account)
	if err != nil {
		return nil, err
	}
	done, err := acceptedE2EEMutation(account, mutation.ID)
	if err != nil {
		return nil, err
	}
	if !done {
		if err := chatpb.VerifyE2EERevocation(account.SSKPublicKey, req.Sig, userID, req.TargetDeviceID, req.CreatedAt); err != nil {
			return nil, err
		}
		targetErr := o.e2ee.CheckActiveDevice(ctx, userID, req.TargetDeviceID)
		if targetErr != nil && !errors.Is(targetErr, eerrs.ErrDeviceRevoked) {
			return nil, targetErr
		}
		mutation.Revocations = []chatdb.E2EERevocation{{UserID: userID, DeviceID: req.TargetDeviceID, Signature: req.Sig, CreatedAt: time.UnixMilli(req.CreatedAt).UTC()}}
		if err := o.e2ee.RunAccountMutation(ctx, userID, mutation); err != nil {
			return nil, err
		}
	}
	if err := o.invalidateEncryptionDirectory(ctx, userID); err != nil {
		return nil, err
	}
	o.e2eeIM.notifyDevicesChanged(ctx, userID)
	return &chatpb.E2EEDeviceRevokeResp{}, nil
}

func (o *chatSvr) e2eeCurrentSSK(ctx context.Context, userID string) ([]byte, error) {
	accounts, err := o.e2ee.FindPublicAccounts(ctx, []string{userID})
	if err != nil {
		return nil, err
	}
	if len(accounts) != 1 {
		return nil, errs.ErrNoPermission.WrapMsg("encryption account not available")
	}
	return accounts[0].SSKPublicKey, nil
}
