package chat

import (
	"context"
	"time"

	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/log"
	"google.golang.org/protobuf/proto"
)

func (o *chatSvr) E2EEDeviceFind(ctx context.Context, req *chatpb.E2EEDeviceFindReq) (*chatpb.E2EEDeviceFindResp, error) {
	_, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	resp := &chatpb.E2EEDeviceFindResp{Users: make([]*chatpb.E2EEPublicDirectoryEntry, 0, len(req.UserIDs))}
	for _, userID := range req.UserIDs {
		entry, err := o.e2eePublicDirectory(ctx, userID)
		if err != nil {
			return nil, err
		}
		if entry != nil {
			resp.Users = append(resp.Users, entry)
		}
	}
	return resp, nil
}

func (o *chatSvr) e2eePublicDirectory(ctx context.Context, userID string) (*chatpb.E2EEPublicDirectoryEntry, error) {
	result := o.e2eeDirectoryLoads.DoChan(userID, func() (any, error) {
		// A disconnected waiter must not cancel the shared lookup.
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		for attempt := 0; attempt < 3; attempt++ {
			cached, err := o.e2eeCache.LoadDirectory(loadCtx, userID)
			if err != nil {
				log.ZWarn(loadCtx, "E2EE directory cache unavailable", eerrs.RedactE2EEError(err), "userID", userID)
				return o.readE2EEPublicDirectory(loadCtx, userID)
			}
			if cached.Found {
				if len(cached.Data) == 0 {
					return (*chatpb.E2EEPublicDirectoryEntry)(nil), nil
				}
				entry := &chatpb.E2EEPublicDirectoryEntry{}
				if err := proto.Unmarshal(cached.Data, entry); err == nil && entry.UserID == userID {
					if entry.Devices == nil {
						entry.Devices = []*chatpb.E2EEPublicDevice{}
					}
					if entry.Revocations == nil {
						entry.Revocations = []*chatpb.E2EEPublicRevocation{}
					}
					return entry, nil
				}
				log.ZWarn(loadCtx, "E2EE directory cache entry invalid", nil, "userID", userID)
			}
			entry, err := o.readE2EEPublicDirectory(loadCtx, userID)
			if err != nil {
				return nil, err
			}
			var raw []byte
			if entry != nil {
				raw, err = proto.Marshal(entry)
				if err != nil {
					return nil, err
				}
			}
			stored, err := o.e2eeCache.StoreDirectory(loadCtx, userID, cached.Version, raw)
			if err != nil {
				// The write outcome is unknown; never return a possibly invalidated read.
				log.ZWarn(loadCtx, "E2EE directory cache write failed", eerrs.RedactE2EEError(err), "userID", userID)
				return nil, eerrs.ErrRetryLater
			}
			if stored {
				return entry, nil
			}
			// A mutation invalidated this load. Read again using its new token.
		}
		return nil, eerrs.ErrRetryLater
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return nil, loaded.Err
		}
		return loaded.Val.(*chatpb.E2EEPublicDirectoryEntry), nil
	}
}

func (o *chatSvr) readE2EEPublicDirectory(ctx context.Context, userID string) (*chatpb.E2EEPublicDirectoryEntry, error) {
	ids := []string{userID}
	accounts, err := o.e2ee.FindPublicAccounts(ctx, ids)
	if err != nil || len(accounts) == 0 {
		return nil, err
	}
	a := accounts[0]
	entry := &chatpb.E2EEPublicDirectoryEntry{
		UserID: a.UserID, AmkPub: a.AMKPublicKey, AmkVersion: a.AMKVersion,
		SskPub: a.SSKPublicKey, SskSig: a.SSKSignature,
		Devices: []*chatpb.E2EEPublicDevice{}, Revocations: []*chatpb.E2EEPublicRevocation{}, PreviousSsks: []*chatpb.E2EEPreviousSSK{},
	}
	// Signing keys an account reset replaced: certificates and revocations they signed count for
	// messages sent before the reset.
	for _, previous := range a.PreviousSSKs {
		entry.PreviousSsks = append(entry.PreviousSsks, &chatpb.E2EEPreviousSSK{SskPub: previous.Public, Until: previous.Until.UnixMilli()})
	}
	devices, err := o.e2ee.FindDevices(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, device := range devices {
		entry.Devices = append(entry.Devices, &chatpb.E2EEPublicDevice{
			DeviceID: device.DeviceID, DskPub: device.DSKPublicKey, EncPub: device.EncryptionPublicKey,
			Cert: device.Certificate, Platform: device.Platform, Status: device.Status, IssuedAt: device.CreatedAt.UnixMilli(),
		})
	}
	revocations, err := o.e2ee.FindRevocations(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, revoked := range revocations {
		entry.Revocations = append(entry.Revocations, &chatpb.E2EEPublicRevocation{
			DeviceID: revoked.DeviceID, Sig: revoked.Signature, CreatedAt: revoked.CreatedAt.UnixMilli(),
		})
	}
	return entry, nil
}
