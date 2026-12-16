package chat

import (
	"bytes"
	"context"
	"crypto/subtle"
	"strings"
	"time"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/db/dbutil"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"google.golang.org/protobuf/proto"
)

// E2EEAccountReset replaces an account whose recovery code and devices are all lost
// (react-native-chat docs/openim/XIM_E2EE_GROUP_KEY_DESIGN_2026-12-02.md §12.2):
//
//  1. a durable account journal entry revokes every device and, when it completes, installs the new
//     signing key, keeping the old one listed with the reset time;
//  2. the group-key account gets the new signing key and a single AEK one version after the old
//     current one, so copies sealed to the old keys stop counting and every group re-keys;
//  3. the account's devices and the other members of its conversations are told, and any of those
//     members online seals the existing group keys to the new AEK.
//
// A retry of the same request (same keys, any fresh or the same code) resumes where it stopped.
func (o *chatSvr) E2EEAccountReset(ctx context.Context, req *chatpb.E2EEAccountResetReq) (*chatpb.E2EEAccountResetResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	if !verifyE2EEAEK(req.SskPublic, userID, req.Aek.Version, req.Aek.Public, req.Aek.Signature) {
		return nil, errs.ErrArgs.WrapMsg("account key signature does not verify")
	}
	existing, err := o.groupKeys.AccountKey(ctx, userID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, errs.ErrArgs.WrapMsg("encryption is not on for this account")
	}
	current := existing.Current()
	applied := bytes.Equal(existing.SSKPublic, req.SskPublic) && current.Version == req.Aek.Version && bytes.Equal(current.Public, req.Aek.Public)
	if !applied && (bytes.Equal(existing.SSKPublic, req.SskPublic) || req.Aek.Version != current.Version+1) {
		return nil, eerrs.ErrKeyVersionStale
	}
	account, err := o.encryptionAccountSnapshot(ctx, userID)
	if err != nil {
		return nil, err
	}
	// The journal entry and the verification code are bound to the new keys, not to the code or to
	// the sealed secrets (sealing is randomized), so a retry can resume the same reset but a code
	// never authorizes different keys.
	plan := proto.Clone(req).(*chatpb.E2EEAccountResetReq)
	plan.VerifyCode, plan.Sealed = "", nil
	mutation, err := newE2EEAccountMutation(userID, chatdb.E2EEMutationReset, plan, account)
	if err != nil {
		return nil, err
	}
	done, err := acceptedE2EEMutation(account, mutation.ID)
	if err != nil {
		return nil, err
	}
	if err := o.authorizeEncryptionReset(ctx, userID, e2eeResetVerification{Email: req.Email, AreaCode: req.AreaCode, PhoneNumber: req.PhoneNumber, Code: req.VerifyCode}, mutation.ID); err != nil {
		return nil, err
	}
	if !done {
		if applied || bytes.Equal(account.SSKPublicKey, req.SskPublic) {
			return nil, eerrs.ErrKeyVersionStale
		}
		devices, err := o.e2ee.FindDevices(ctx, []string{userID})
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(devices))
		for _, device := range devices {
			if device.UserID == userID && device.Status != chatdb.E2EEDeviceRevoked {
				ids = append(ids, device.DeviceID)
			}
		}
		mutation.Reset = &chatdb.E2EEAccountResetPlan{SSKPublicKey: req.SskPublic, DeviceIDs: ids, At: time.Now().UTC()}
		// The account revision check rejects a device registered since the snapshot.
		if err := o.e2ee.RunAccountMutation(ctx, userID, mutation); err != nil {
			return nil, err
		}
	}
	if !applied {
		aek := chatdb.E2EEAccountAEK{Version: req.Aek.Version, Public: req.Aek.Public, Signature: req.Aek.Signature, CreatedAt: time.Now().UTC()}
		updated, err := o.groupKeys.ResetAccountKey(ctx, userID, existing.SSKPublic, current.Version, req.SskPublic, aek, req.Sealed, aek.CreatedAt)
		if err != nil {
			return nil, err
		}
		if !updated {
			// The same request may have finished meanwhile; anything else is a different reset.
			latest, err := o.groupKeys.AccountKey(ctx, userID)
			if err != nil {
				return nil, err
			}
			if latest == nil || !bytes.Equal(latest.SSKPublic, req.SskPublic) || !bytes.Equal(latest.Current().Public, req.Aek.Public) {
				return nil, eerrs.ErrKeyVersionStale
			}
		}
		log.ZInfo(ctx, "E2EE account reset", "userID", userID, "aekVersion", req.Aek.Version)
	}
	if err := o.invalidateEncryptionDirectory(ctx, userID); err != nil {
		return nil, err
	}
	o.notifyAccountReset(ctx, userID)
	return &chatpb.E2EEAccountResetResp{}, nil
}

type e2eeResetVerification struct{ Email, AreaCode, PhoneNumber, Code string }

// authorizeEncryptionReset checks a verification code sent to the signed-in account's own email or
// phone. The code is consumed for this one operation: a retry of the same operation may present it
// again, nothing else can. The deployment's super code works here only outside production
// (superCodeResets, from DEPLOY_ENV): test accounts there get no real email (2026-12-16).
func (o *chatSvr) authorizeEncryptionReset(ctx context.Context, userID string, proof e2eeResetVerification, operationHash string) error {
	email := proof.Email != ""
	if userID == "" || len(proof.Code) < 4 || len(proof.Code) > 16 || strings.IndexFunc(proof.Code, func(c rune) bool { return c < '0' || c > '9' }) >= 0 ||
		(email && (proof.AreaCode != "" || proof.PhoneNumber != "" || len(proof.Email) > 254)) ||
		(!email && (proof.AreaCode == "" || proof.PhoneNumber == "" || len(proof.AreaCode) > 8 || len(proof.PhoneNumber) > 32)) {
		return errs.ErrArgs.WrapMsg("invalid encryption reset verification")
	}
	account, credentialAccount, credentialType := proof.Email, proof.Email, constant.CredentialEmail
	superCode := false
	if email {
		superCode = o.conf.Mail.Use == constant.VerifySuperCode && o.superCodeResets
		if o.conf.Mail.Use != constant.VerifyMail && !superCode {
			return errs.ErrNoPermission.WrapMsg("encryption reset requires delivered email verification")
		}
	} else {
		superCode = o.conf.Phone.Use == constant.VerifySuperCode && o.superCodeResets
		if o.conf.Phone.Use != constant.VerifyALi && !superCode {
			return errs.ErrNoPermission.WrapMsg("encryption reset requires delivered phone verification")
		}
		account = o.verifyCodeJoin(proof.AreaCode, proof.PhoneNumber)
		credentialAccount = BuildCredentialPhone(proof.AreaCode, proof.PhoneNumber)
		credentialType = constant.CredentialPhone
	}
	credential, err := o.Database.TakeCredentialByAccount(ctx, credentialAccount)
	if dbutil.IsDBNotFound(err) {
		credential, err = nil, nil
	}
	if err != nil {
		return err
	}
	if credential == nil || credential.UserID != userID || credential.Type != credentialType {
		return errs.ErrNoPermission.WrapMsg("verification credential does not belong to encryption account")
	}
	if superCode {
		if o.Code.SuperCode == "" || subtle.ConstantTimeCompare([]byte(o.Code.SuperCode), []byte(proof.Code)) != 1 {
			return eerrs.ErrVerifyCodeNotMatch.Wrap()
		}
		return nil
	}
	last, err := o.Database.TakeLastVerifyCode(ctx, account)
	if dbutil.IsDBNotFound(err) {
		return eerrs.ErrVerifyCodeExpired.Wrap()
	}
	if err != nil {
		return err
	}
	// Only a code requested for this purpose: a login or password code does not reset encryption.
	if last.Account != account || last.UsedFor != constant.VerificationCodeForEncryptionReset {
		return eerrs.ErrVerifyCodeNotMatch.Wrap()
	}
	limit := o.Code.ValidCount
	if limit < 1 || limit > 100 {
		limit = 5
	}
	operation := "xim-e2ee-reset-v1:" + operationHash
	if err := o.checkVerifyCodeAttempt(ctx, last, proof.Code, limit, operation); err != nil {
		return err
	}
	// Expiry, attempts, ownership and one-time use are checked again atomically; losing here means
	// another operation consumed the code in between.
	accepted, err := o.Database.ConsumeVerifyCodeForOperation(ctx, last.ID, account, proof.Code, operation, limit, time.Now().UTC())
	if err != nil {
		return err
	}
	if !accepted {
		return eerrs.ErrVerifyCodeUsed.Wrap()
	}
	return nil
}

// notifyAccountReset tells the account's devices (an old one still signed in signs out) and the other
// members of every conversation the account had keys for: one of them online gives the new account
// key copies of the existing group keys. Best effort and off the request path; a member's next
// message in that conversation does the same.
func (o *chatSvr) notifyAccountReset(ctx context.Context, userID string) {
	o.e2eeIM.notifyDevicesChanged(ctx, userID)
	go func() {
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		conversations := map[string]bool{}
		for after := ""; ; {
			page, err := o.groupKeys.UserWrapPage(bounded, userID, after, chatpb.E2EEGroupKeyMaxPage)
			if err != nil {
				log.ZWarn(bounded, "E2EE reset notice failed", eerrs.RedactE2EEError(err), "userID", userID)
				return
			}
			for _, wrap := range page.Wraps {
				conversations[wrap.ConversationID] = true
			}
			if page.Next == "" {
				break
			}
			after = page.Next
		}
		o.askMembersToShare(bounded, userID, conversations)
	}()
}

// notifyFirstAccountKey asks the other members of every encrypted conversation the account is
// already in to give its new account key copies of the existing group keys, so history sent
// before it enabled encryption opens without waiting for someone to send. Best effort and off
// the request path, like notifyAccountReset.
func (o *chatSvr) notifyFirstAccountKey(ctx context.Context, userID string) {
	go func() {
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		candidates, err := o.e2eeIM.conversations(bounded, userID)
		if err != nil {
			log.ZWarn(bounded, "E2EE enrolment notice failed", eerrs.RedactE2EEError(err), "userID", userID)
			return
		}
		encrypted := map[string]bool{}
		for _, conversationID := range candidates {
			latest, err := o.groupKeys.LatestGroupKey(bounded, conversationID)
			if err != nil {
				log.ZWarn(bounded, "E2EE enrolment notice failed", eerrs.RedactE2EEError(err), "userID", userID)
				return
			}
			if latest != nil {
				encrypted[conversationID] = true
			}
		}
		o.askMembersToShare(bounded, userID, encrypted)
	}()
}

// askMembersToShare sends the other members of each conversation a roster notice; an online
// member's client then seals the group keys to the account's current key.
func (o *chatSvr) askMembersToShare(ctx context.Context, userID string, conversations map[string]bool) {
	for conversationID := range conversations {
		if ctx.Err() != nil {
			return
		}
		members, err := o.e2eeIM.members(ctx, userID, conversationID)
		if err != nil {
			continue // left the conversation, or it is gone
		}
		for member := range members {
			if member == userID {
				continue
			}
			if err := o.e2eeIM.sendHint(ctx, member, "xim.e2ee.roster", map[string]string{"conversationID": conversationID}); err != nil {
				log.ZWarn(ctx, "E2EE roster notice failed", eerrs.RedactE2EEError(err), "userID", member)
			}
		}
	}
}
