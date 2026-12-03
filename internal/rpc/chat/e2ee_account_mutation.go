package chat

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"time"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"google.golang.org/protobuf/proto"
)

func newE2EEAccountMutation(userID, kind string, request proto.Message, account chatdb.E2EEAccount) (chatdb.E2EEAccountMutation, error) {
	payload, err := (proto.MarshalOptions{Deterministic: true}).Marshal(request)
	if err != nil {
		return chatdb.E2EEAccountMutation{}, err
	}
	hash := sha256.New()
	for _, field := range []string{userID, kind, string(request.ProtoReflect().Descriptor().FullName())} {
		if _, err := hash.Write(binary.BigEndian.AppendUint32(nil, uint32(len(field)))); err != nil {
			return chatdb.E2EEAccountMutation{}, err
		}
		if _, err := hash.Write([]byte(field)); err != nil {
			return chatdb.E2EEAccountMutation{}, err
		}
	}
	if _, err := hash.Write(payload); err != nil {
		return chatdb.E2EEAccountMutation{}, err
	}
	return chatdb.E2EEAccountMutation{
		ID: hex.EncodeToString(hash.Sum(nil)), Kind: kind, ExpectedVersion: account.BackupKeyVersion, ExpectedRevision: account.Revision,
		ExpectedSSK: account.SSKPublicKey, CreatedAt: time.Now().UTC(), Registrations: []chatdb.E2EEDeviceRegistration{},
		Revocations: []chatdb.E2EERevocation{},
	}, nil
}

func acceptedE2EEMutation(account chatdb.E2EEAccount, id string) (bool, error) {
	for _, done := range account.CompletedMutations {
		if done == id {
			return true, nil
		}
	}
	for _, rejected := range account.RejectedMutations {
		if rejected.ID != id {
			continue
		}
		switch rejected.Code {
		case eerrs.ErrDeviceLimit.Code():
			return true, eerrs.ErrDeviceLimit
		case eerrs.ErrDeviceRevoked.Code():
			return true, eerrs.ErrDeviceRevoked
		default:
			return true, errs.ErrArgs.WrapMsg("account write rejected")
		}
	}
	return false, nil
}

func (o *chatSvr) encryptionAccountSnapshot(ctx context.Context, userID string) (chatdb.E2EEAccount, error) {
	if err := o.e2ee.RecoverAccountMutations(ctx, userID); err != nil {
		return chatdb.E2EEAccount{}, err
	}
	return o.e2ee.TakeAccountSnapshot(ctx, userID)
}

func (o *chatSvr) invalidateEncryptionDirectory(ctx context.Context, userID string) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = o.e2eeCache.InvalidateDirectory(ctx, userID); err == nil {
			o.e2eeDirectoryLoads.Forget(userID)
			return nil
		}
	}
	log.ZError(ctx, "E2EE directory invalidation failed", eerrs.RedactE2EEError(err), "userID", userID)
	return eerrs.ErrRetryLater
}
