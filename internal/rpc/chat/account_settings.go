package chat

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openimsdk/chat/pkg/common/db/dbutil"
	constantpb "github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/errs"

	"github.com/openimsdk/chat/pkg/common/constant"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/chat/pkg/protocol/chat"
)

// The settings pages 意见反馈, 设备 and 注销账号.

const (
	feedbackMinRunes   = 5
	feedbackMaxRunes   = 500
	feedbackMaxImages  = 3
	feedbackDailyLimit = 20
	// A sign-in older than this is no longer listed as a device: its token has run out.
	deviceWindow = 90 * 24 * time.Hour
	// DeletionGrace is how long an account waits before it is deleted; signing in calls it off.
	DeletionGrace = 7 * 24 * time.Hour
)

// selfUser is the signed-in user, who may act only on their own account; an administrator may
// act on any.
func selfUser(ctx context.Context, userID string) (string, error) {
	opUserID, userType, err := mctx.Check(ctx)
	if err != nil {
		return "", err
	}
	if userType == constant.AdminUser && userID != "" {
		return userID, nil
	}
	if userType != constant.NormalUser || userID != "" && userID != opUserID {
		return "", errs.ErrNoPermission.WrapMsg("only for the user themselves")
	}
	return opUserID, nil
}

func checkFeedback(req *chat.AddFeedbackReq) error {
	content := strings.TrimSpace(req.Content)
	if n := utf8.RuneCountInString(content); n < feedbackMinRunes || n > feedbackMaxRunes {
		return errs.ErrArgs.WrapMsg("feedback must be 5 to 500 characters")
	}
	if len(req.Images) > feedbackMaxImages {
		return errs.ErrArgs.WrapMsg("at most 3 images")
	}
	for _, image := range req.Images {
		if len(image) > 1024 || !strings.HasPrefix(image, "https://") && !strings.HasPrefix(image, "http://") {
			return errs.ErrArgs.WrapMsg("image must be an uploaded file's URL")
		}
	}
	if len(req.AppVersion) > 64 || len(req.System) > 64 {
		return errs.ErrArgs.WrapMsg("app version or system too long")
	}
	return nil
}

func (o *chatSvr) AddFeedback(ctx context.Context, req *chat.AddFeedbackReq) (*chat.AddFeedbackResp, error) {
	userID, err := selfUser(ctx, req.UserID)
	if err != nil {
		return nil, err
	}
	if err := checkFeedback(req); err != nil {
		return nil, err
	}
	now := time.Now()
	count, err := o.Database.CountFeedbackSince(ctx, userID, now.Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	if count >= feedbackDailyLimit {
		return nil, eerrs.ErrRetryLater.WrapMsg("too much feedback today")
	}
	err = o.Database.AddFeedback(ctx, &chatdb.Feedback{
		UserID:     userID,
		Content:    strings.TrimSpace(req.Content),
		Images:     req.Images,
		AppVersion: req.AppVersion,
		System:     req.System,
		Platform:   req.Platform,
		CreateTime: now,
	})
	if err != nil {
		return nil, err
	}
	return &chat.AddFeedbackResp{}, nil
}

// loginDevices turns the newest record on each platform into the devices still signed in,
// newest first; a platform signed out from 设备 since its last sign-in is left out.
func loginDevices(records []*chatdb.UserLoginRecord) []*chat.LoginDevice {
	devices := make([]*chat.LoginDevice, 0, len(records))
	for _, record := range records {
		id := constantpb.PlatformNameToID(record.Platform)
		if record.SignedOut || id == 0 {
			continue
		}
		devices = append(devices, &chat.LoginDevice{
			PlatformID: int32(id),
			Platform:   record.Platform,
			DeviceID:   record.DeviceID,
			Ip:         record.IP,
			LoginTime:  record.LoginTime.UnixMilli(),
		})
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].LoginTime > devices[j].LoginTime })
	return devices
}

func (o *chatSvr) FindLoginDevices(ctx context.Context, req *chat.FindLoginDevicesReq) (*chat.FindLoginDevicesResp, error) {
	userID, err := selfUser(ctx, req.UserID)
	if err != nil {
		return nil, err
	}
	records, err := o.Database.LatestLogins(ctx, userID, time.Now().Add(-deviceWindow))
	if err != nil {
		return nil, err
	}
	return &chat.FindLoginDevicesResp{Devices: loginDevices(records)}, nil
}

// SignOutDevices records the platforms as signed out; the caller also ends their OpenIM tokens.
func (o *chatSvr) SignOutDevices(ctx context.Context, req *chat.SignOutDevicesReq) (*chat.SignOutDevicesResp, error) {
	userID, err := selfUser(ctx, req.UserID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	records := make([]*chatdb.UserLoginRecord, 0, len(req.PlatformIDs))
	for _, id := range req.PlatformIDs {
		name := constantpb.PlatformIDToName(int(id))
		if name == "" {
			return nil, errs.ErrArgs.WrapMsg("unknown platform")
		}
		records = append(records, &chatdb.UserLoginRecord{UserID: userID, LoginTime: now, Platform: name, SignedOut: true})
	}
	if len(records) > 0 {
		if err := o.Database.AddLoginRecords(ctx, records...); err != nil {
			return nil, err
		}
	}
	return &chat.SignOutDevicesResp{}, nil
}

// ApplyDeleteAccount checks a code sent to the account's email and sets the account to be
// deleted after the grace period. The caller has checked the user owns no group, and signs the
// user out everywhere.
func (o *chatSvr) ApplyDeleteAccount(ctx context.Context, req *chat.ApplyDeleteAccountReq) (*chat.ApplyDeleteAccountResp, error) {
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
	if attribute.Email == "" {
		return nil, eerrs.ErrNoEmail.WrapMsg("no email to verify with")
	}
	codeID, err := o.verifyCode(ctx, attribute.Email, req.VerifyCode, mail)
	if err != nil {
		return nil, err
	}
	deleteTime := time.Now().Add(DeletionGrace).UnixMilli()
	if err := o.Database.UpdateUseInfo(ctx, userID, map[string]any{"delete_time": deleteTime}, nil, nil); err != nil {
		return nil, err
	}
	if codeID != "" {
		if err := o.Database.DelVerifyCode(ctx, codeID); err != nil {
			return nil, err
		}
	}
	return &chat.ApplyDeleteAccountResp{DeleteTime: deleteTime}, nil
}

func (o *chatSvr) FindDueDeletions(ctx context.Context, req *chat.FindDueDeletionsReq) (*chat.FindDueDeletionsResp, error) {
	if _, err := mctx.CheckAdmin(ctx); err != nil {
		return nil, err
	}
	limit := int64(req.Limit)
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	ids, err := o.Database.FindDueDeletion(ctx, req.Before, limit)
	if err != nil {
		return nil, err
	}
	return &chat.FindDueDeletionsResp{UserIDs: ids}, nil
}

// pendingDeletion is checked at sign-in: an account past its delete time is gone, one waiting to
// be deleted is kept, and the caller tells the app so.
func (o *chatSvr) pendingDeletion(ctx context.Context, userID string) (canceled bool, err error) {
	attribute, err := o.Database.TakeAttributeByUserID(ctx, userID)
	if dbutil.IsDBNotFound(err) {
		return false, nil
	}
	if err != nil || attribute.DeleteTime == 0 {
		return false, err
	}
	if time.Now().UnixMilli() >= attribute.DeleteTime {
		return false, eerrs.ErrAccountNotFound.WrapMsg("account deleted")
	}
	if err := o.Database.UpdateUseInfo(ctx, userID, map[string]any{"delete_time": 0}, nil, nil); err != nil {
		return false, err
	}
	return true, nil
}
