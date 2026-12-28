package chat

import (
	"context"
	"github.com/openimsdk/chat/pkg/common/password"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openimsdk/tools/errs"
	"golang.org/x/crypto/bcrypt"

	"github.com/openimsdk/chat/pkg/common/constant"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/chat/pkg/protocol/chat"
)

// 最后在线时间 and 两步验证.

const (
	twoStepHintMaxRunes = 32
	// twoStepMaxDevices is how many trusted devices are kept; the oldest is forgotten first.
	twoStepMaxDevices = 20
	// After twoStepMaxFails wrong extra passwords in a row, sign-in waits twoStepLockout.
	twoStepMaxFails  = 5
	twoStepLockout   = 15 * time.Minute
	lastSeenMaxUsers = 100
)

// SetLastSeen keeps when a user was last online; OpenIM's webhooks call it through the API.
func (o *chatSvr) SetLastSeen(ctx context.Context, req *chat.SetLastSeenReq) (*chat.SetLastSeenResp, error) {
	if _, err := mctx.CheckAdmin(ctx); err != nil {
		return nil, err
	}
	if req.UserID == "" || req.Time <= 0 {
		return nil, errs.ErrArgs.WrapMsg("userID and time are required")
	}
	if err := o.Database.UpdateUseInfo(ctx, req.UserID, map[string]any{"last_seen": req.Time}, nil, nil); err != nil {
		return nil, err
	}
	return &chat.SetLastSeenResp{}, nil
}

// FindLastSeen is the raw times and settings; the API decides what a viewer may see.
func (o *chatSvr) FindLastSeen(ctx context.Context, req *chat.FindLastSeenReq) (*chat.FindLastSeenResp, error) {
	if _, err := mctx.CheckAdmin(ctx); err != nil {
		return nil, err
	}
	if len(req.UserIDs) == 0 || len(req.UserIDs) > lastSeenMaxUsers {
		return nil, errs.ErrArgs.WrapMsg("1 to 100 userIDs")
	}
	attributes, err := o.Database.FindAttribute(ctx, req.UserIDs)
	if err != nil {
		return nil, err
	}
	resp := &chat.FindLastSeenResp{}
	for _, attribute := range attributes {
		seen := attribute.LastSeen
		if seen == 0 {
			// Not online since this was kept: the newest sign-in is the best there is.
			logins, err := o.Database.LatestLogins(ctx, attribute.UserID, time.Now().Add(-deviceWindow))
			if err != nil {
				return nil, err
			}
			for _, login := range logins {
				if t := login.LoginTime.UnixMilli(); t > seen {
					seen = t
				}
			}
		}
		resp.Users = append(resp.Users, &chat.LastSeen{
			UserID:        attribute.UserID,
			LastSeen:      seen,
			AllowLastSeen: constant.LastSeenAudience(attribute.AllowLastSeen),
		})
	}
	return resp, nil
}

func checkTwoStepPassword(password, hint string) error {
	// The md5 the app sends, never the password itself.
	if len(password) != 32 {
		return errs.ErrArgs.WrapMsg("password must be an md5")
	}
	if utf8.RuneCountInString(hint) > twoStepHintMaxRunes {
		return errs.ErrArgs.WrapMsg("hint is at most 32 characters")
	}
	return nil
}

// SetTwoStep turns two-step verification on, or changes its extra password, after an email code.
func (o *chatSvr) SetTwoStep(ctx context.Context, req *chat.SetTwoStepReq) (*chat.SetTwoStepResp, error) {
	userID, err := mctx.CheckUser(ctx)
	if err != nil {
		return nil, err
	}
	if req.UserID != "" && req.UserID != userID {
		return nil, errs.ErrNoPermission.WrapMsg("only for the user themselves")
	}
	hint := strings.TrimSpace(req.Hint)
	if err := checkTwoStepPassword(req.Password, hint); err != nil {
		return nil, err
	}
	account, err := o.Database.TakeAccount(ctx, userID)
	if err != nil {
		return nil, err
	}
	if password.Verify(account.Password, req.Password) {
		return nil, eerrs.ErrTwoStepSame.Wrap()
	}
	attribute, err := o.Database.TakeAttributeByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if attribute.Email == "" {
		return nil, eerrs.ErrNoEmail.WrapMsg("no email to verify with")
	}
	codeID, err := o.verifyCode(ctx, attribute.Email, req.VerifyCode, mail)
	if err != nil {
		return nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, errs.Wrap(err)
	}
	devices := []string{}
	if req.DeviceID != "" {
		devices = append(devices, req.DeviceID)
	}
	update := map[string]any{"two_step_hash": string(hash), "two_step_hint": hint, "two_step_devices": devices, "two_step_fails": 0, "two_step_fail_time": 0}
	if err := o.Database.UpdateUseInfo(ctx, userID, update, nil, nil); err != nil {
		return nil, err
	}
	if codeID != "" {
		if err := o.Database.DelVerifyCode(ctx, codeID); err != nil {
			return nil, err
		}
	}
	return &chat.SetTwoStepResp{}, nil
}

// DisableTwoStep turns it off; the current extra password is asked again.
func (o *chatSvr) DisableTwoStep(ctx context.Context, req *chat.DisableTwoStepReq) (*chat.DisableTwoStepResp, error) {
	userID, err := mctx.CheckUser(ctx)
	if err != nil {
		return nil, err
	}
	if req.UserID != "" && req.UserID != userID {
		return nil, errs.ErrNoPermission.WrapMsg("only for the user themselves")
	}
	attribute, err := o.Database.TakeAttributeByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if attribute.TwoStepHash == "" {
		return &chat.DisableTwoStepResp{}, nil
	}
	if err := o.checkTwoStep(ctx, attribute, req.Password, time.Now()); err != nil {
		return nil, err
	}
	if err := o.Database.UpdateUseInfo(ctx, userID, twoStepOff(), nil, nil); err != nil {
		return nil, err
	}
	return &chat.DisableTwoStepResp{}, nil
}

func twoStepOff() map[string]any {
	return map[string]any{"two_step_hash": "", "two_step_hint": "", "two_step_devices": []string{}, "two_step_fails": 0, "two_step_fail_time": 0}
}

// checkTwoStep compares the extra password, counting wrong ones: after twoStepMaxFails in a row
// it is not even compared until twoStepLockout has passed.
func (o *chatSvr) checkTwoStep(ctx context.Context, attribute *chatdb.Attribute, password string, now time.Time) error {
	if attribute.TwoStepFails >= twoStepMaxFails && now.Sub(time.UnixMilli(attribute.TwoStepFailTime)) < twoStepLockout {
		return eerrs.ErrTwoStepLocked.Wrap()
	}
	if bcrypt.CompareHashAndPassword([]byte(attribute.TwoStepHash), []byte(password)) != nil {
		fails := attribute.TwoStepFails + 1
		if fails > twoStepMaxFails {
			fails = 1 // the lockout has passed: a new run of tries
		}
		if err := o.Database.UpdateUseInfo(ctx, attribute.UserID, map[string]any{"two_step_fails": fails, "two_step_fail_time": now.UnixMilli()}, nil, nil); err != nil {
			return err
		}
		return eerrs.ErrTwoStepWrong.Wrap()
	}
	return nil
}

// trustedDevices adds a device to the trusted ones, newest last, keeping twoStepMaxDevices.
func trustedDevices(devices []string, deviceID string) []string {
	kept := make([]string, 0, len(devices)+1)
	for _, d := range devices {
		if d != deviceID {
			kept = append(kept, d)
		}
	}
	kept = append(kept, deviceID)
	if len(kept) > twoStepMaxDevices {
		kept = kept[len(kept)-twoStepMaxDevices:]
	}
	return kept
}

func trusts(devices []string, deviceID string) bool {
	if deviceID == "" {
		return false
	}
	for _, d := range devices {
		if d == deviceID {
			return true
		}
	}
	return false
}

// loginTwoStep is the second step of a sign-in: on a device not yet trusted, the extra password,
// or an email code that turns two-step verification off. It returns the code's ID to delete.
func (o *chatSvr) loginTwoStep(ctx context.Context, userID string, req *chat.LoginReq) (string, error) {
	attribute, err := o.Database.TakeAttributeByUserID(ctx, userID)
	if err != nil {
		return "", err
	}
	if attribute.TwoStepHash == "" || trusts(attribute.TwoStepDevices, req.DeviceID) {
		return "", nil
	}
	if req.TwoStepResetCode != "" {
		if attribute.Email == "" {
			return "", eerrs.ErrNoEmail.WrapMsg("no email to verify with")
		}
		codeID, err := o.verifyCode(ctx, attribute.Email, req.TwoStepResetCode, mail)
		if err != nil {
			return "", err
		}
		return codeID, o.Database.UpdateUseInfo(ctx, userID, twoStepOff(), nil, nil)
	}
	if req.TwoStepPassword == "" {
		return "", eerrs.ErrTwoStepRequired.WrapMsg(attribute.TwoStepHint)
	}
	if err := o.checkTwoStep(ctx, attribute, req.TwoStepPassword, time.Now()); err != nil {
		return "", err
	}
	update := map[string]any{"two_step_fails": 0, "two_step_fail_time": 0}
	if req.DeviceID != "" {
		update["two_step_devices"] = trustedDevices(attribute.TwoStepDevices, req.DeviceID)
	}
	return "", o.Database.UpdateUseInfo(ctx, userID, update, nil, nil)
}
