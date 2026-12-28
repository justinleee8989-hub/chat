package chat

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/db/dbutil"
	table "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/chat/pkg/protocol/common"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/utils/datautil"
	"github.com/openimsdk/tools/utils/stringutil"
)

func DbToPbAttribute(attribute *table.Attribute) *common.UserPublicInfo {
	if attribute == nil {
		return nil
	}
	return &common.UserPublicInfo{
		UserID:   attribute.UserID,
		Account:  attribute.Account,
		Email:    attribute.Email,
		Nickname: attribute.Nickname,
		FaceURL:  attribute.FaceURL,
		Gender:   attribute.Gender,
		Level:    attribute.Level,
		Bio:      attribute.Bio,
		Birth:    birthMilli(attribute.BirthTime),
		// What others may do with this user, so an app can say so before it is refused.
		AllowAddFriend:   attribute.AllowAddFriend,
		AllowCall:        constant.CallAudience(attribute.AllowCall),
		AllowGroupInvite: constant.GroupInviteAudience(attribute.AllowGroupInvite),
	}
}

func DbToPbAttributes(attributes []*table.Attribute) []*common.UserPublicInfo {
	return datautil.Slice(attributes, DbToPbAttribute)
}

func DbToPbUserFullInfo(attribute *table.Attribute) *common.UserFullInfo {
	return &common.UserFullInfo{
		UserID:           attribute.UserID,
		Password:         "",
		Account:          attribute.Account,
		PhoneNumber:      attribute.PhoneNumber,
		AreaCode:         attribute.AreaCode,
		Email:            attribute.Email,
		Nickname:         attribute.Nickname,
		FaceURL:          attribute.FaceURL,
		Gender:           attribute.Gender,
		Level:            attribute.Level,
		Birth:            birthMilli(attribute.BirthTime),
		AllowAddFriend:   attribute.AllowAddFriend,
		AllowBeep:        attribute.AllowBeep,
		AllowVibration:   attribute.AllowVibration,
		GlobalRecvMsgOpt: attribute.GlobalRecvMsgOpt,
		RegisterType:     attribute.RegisterType,
		Bio:              attribute.Bio,
		BirthVisibility:  constant.BirthAudience(attribute.BirthVisibility),
		AllowCall:        constant.CallAudience(attribute.AllowCall),
		AllowGroupInvite: constant.GroupInviteAudience(attribute.AllowGroupInvite),
		AllowLastSeen:    constant.LastSeenAudience(attribute.AllowLastSeen),
		AutoDelete:       attribute.AutoDelete,
		TwoStep:          attribute.TwoStepHash != "",
	}
}

// birthMilli is the birthday in Unix milliseconds, 0 when none was set.
func birthMilli(t time.Time) int64 {
	if t.IsZero() || t.UnixMilli() <= 0 {
		return 0
	}
	return t.UnixMilli()
}

func DbToPbUserFullInfos(attributes []*table.Attribute) []*common.UserFullInfo {
	return datautil.Slice(attributes, DbToPbUserFullInfo)
}

func BuildCredentialPhone(areaCode, phone string) string {
	return areaCode + " " + phone
}

func (o *chatSvr) checkRegisterInfo(ctx context.Context, user *chat.RegisterUserInfo, isAdmin bool) error {
	if user == nil {
		return errs.ErrArgs.WrapMsg("user is nil")
	}
	user.Account = strings.TrimSpace(user.Account)
	if user.Email == "" && !(user.PhoneNumber != "" && user.AreaCode != "") && (!isAdmin || user.Account == "") {
		return errs.ErrArgs.WrapMsg("at least one valid account is required")
	}
	if user.PhoneNumber != "" {
		if !strings.HasPrefix(user.AreaCode, "+") {
			user.AreaCode = "+" + user.AreaCode
		}
		if _, err := strconv.ParseUint(user.AreaCode[1:], 10, 64); err != nil {
			return errs.ErrArgs.WrapMsg("area code must be number")
		}
		if _, err := strconv.ParseUint(user.PhoneNumber, 10, 64); err != nil {
			return errs.ErrArgs.WrapMsg("phone number must be number")
		}
		_, err := o.Database.TakeAttributeByPhone(ctx, user.AreaCode, user.PhoneNumber)
		if err == nil {
			return eerrs.ErrPhoneAlreadyRegister.Wrap()
		} else if !dbutil.IsDBNotFound(err) {
			return err
		}
	}
	if user.Account != "" {
		if !stringutil.IsAlphanumeric(user.Account) {
			return errs.ErrArgs.WrapMsg("account must be alphanumeric")
		}
		_, err := o.Database.TakeAttributeByAccount(ctx, user.Account)
		if err == nil {
			return eerrs.ErrAccountAlreadyRegister.Wrap()
		} else if !dbutil.IsDBNotFound(err) {
			return err
		}
	}
	if user.Email != "" {
		if !stringutil.IsValidEmail(user.Email) {
			return errs.ErrArgs.WrapMsg("invalid email")
		}
		_, err := o.Database.TakeAttributeByAccount(ctx, user.Email)
		if err == nil {
			return eerrs.ErrEmailAlreadyRegister.Wrap()
		} else if !dbutil.IsDBNotFound(err) {
			return err
		}
	}
	return nil
}

// redactFullInfoForOthers leaves ordinary users only the public part of anyone else's full
// profile: what /user/find/public would show, plus the birthday audience the API layer needs
// to decide whether the birthday is shown. Phone number, area code, email, notification and
// privacy settings stay with the user and admins.
//
// The birthday itself is trimmed in the API layer (internal/api/chat/profile_privacy.go:
// hideFullInfoBirthdays, then hideOthersBirthAudience clears the audience kept here), because
// only it asks OpenIM who is whose friend. Birth and BirthVisibility pass through here as is.
func redactFullInfoForOthers(actor string, userType int32, users []*common.UserFullInfo) {
	if userType == constant.AdminUser {
		return
	}
	for i, user := range users {
		if user == nil || user.UserID == actor {
			continue
		}
		users[i] = &common.UserFullInfo{
			UserID:           user.UserID,
			Account:          user.Account,
			Nickname:         user.Nickname,
			FaceURL:          user.FaceURL,
			Gender:           user.Gender,
			Level:            user.Level,
			Birth:            user.Birth,
			BirthVisibility:  user.BirthVisibility,
			Bio:              user.Bio,
			AllowAddFriend:   user.AllowAddFriend,
			AllowCall:        user.AllowCall,
			AllowGroupInvite: user.AllowGroupInvite,
		}
	}
}

// redactPublicInfoEmails hides other users' email addresses from non-admin callers.
func redactPublicInfoEmails(actor string, userType int32, users []*common.UserPublicInfo) {
	if userType == constant.AdminUser {
		return
	}
	for _, user := range users {
		if user != nil && user.UserID != actor {
			user.Email = ""
		}
	}
}
