package chat

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"math/rand"
	"strconv"
	"strings"
	"time"

	constantpb "github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/utils/datautil"

	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/openimsdk/tools/mcontext"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/db/dbutil"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/loginlimit"
	"github.com/openimsdk/chat/pkg/common/password"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/chat/pkg/protocol/chat"
)

type verifyType int

const (
	phone verifyType = iota
	mail
)

func (o *chatSvr) verifyCodeJoin(areaCode, phoneNumber string) string {
	return areaCode + " " + phoneNumber
}

func (o *chatSvr) SendVerifyCode(ctx context.Context, req *chat.SendVerifyCodeReq) (*chat.SendVerifyCodeResp, error) {
	// In production an encryption reset does not take the super code (authorizeEncryptionReset):
	// refused here, before a code is typed, not only when the reset is sent (2026-12-16).
	if int(req.UsedFor) == constant.VerificationCodeForEncryptionReset && !o.superCodeResets &&
		((req.Email != "" && o.conf.Mail.Use == constant.VerifySuperCode) || (req.Email == "" && o.conf.Phone.Use == constant.VerifySuperCode)) {
		return nil, errs.ErrNoPermission.WrapMsg("encryption reset requires delivered verification")
	}
	switch int(req.UsedFor) {
	case constant.VerificationCodeForRegister:
		if err := o.Admin.CheckRegister(ctx, req.Ip); err != nil {
			return nil, err
		}
		if req.Email == "" {
			if req.AreaCode == "" || req.PhoneNumber == "" {
				return nil, errs.ErrArgs.WrapMsg("area code or phone number is empty")
			}
			if !strings.HasPrefix(req.AreaCode, "+") {
				req.AreaCode = "+" + req.AreaCode
			}
			if _, err := strconv.ParseUint(req.AreaCode[1:], 10, 64); err != nil {
				return nil, errs.ErrArgs.WrapMsg("area code must be number")
			}
			if _, err := strconv.ParseUint(req.PhoneNumber, 10, 64); err != nil {
				return nil, errs.ErrArgs.WrapMsg("phone number must be number")
			}
		} else {
			if err := chat.EmailCheck(req.Email); err != nil {
				return nil, errs.ErrArgs.WrapMsg("email must be right")
			}
		}
		conf, err := o.Admin.GetConfig(ctx)
		if err != nil {
			return nil, err
		}
		if val := conf[constant.NeedInvitationCodeRegisterConfigKey]; datautil.Contain(strings.ToLower(val), "1", "true", "yes") {
			if req.InvitationCode == "" {
				return nil, errs.ErrArgs.WrapMsg("invitation code is empty")
			}
			if err := o.Admin.CheckInvitationCode(ctx, req.InvitationCode); err != nil {
				return nil, err
			}
		}
	case constant.VerificationCodeForLogin, constant.VerificationCodeForResetPassword, constant.VerificationCodeForDeleteAccount, constant.VerificationCodeForTwoStep, constant.VerificationCodeForEncryptionReset:
		if req.Email == "" {
			_, err := o.Database.TakeAttributeByPhone(ctx, req.AreaCode, req.PhoneNumber)
			if dbutil.IsDBNotFound(err) {
				return nil, eerrs.ErrAccountNotFound.WrapMsg("phone unregistered")
			} else if err != nil {
				return nil, err
			}
		} else {
			_, err := o.Database.TakeAttributeByEmail(ctx, req.Email)
			if dbutil.IsDBNotFound(err) {
				return nil, eerrs.ErrAccountNotFound.WrapMsg("email unregistered")
			} else if err != nil {
				return nil, err
			}
		}

	default:
		return nil, errs.ErrArgs.WrapMsg("used unknown")
	}
	if req.Email != "" {
		switch o.conf.Mail.Use {
		case constant.VerifySuperCode:
			return &chat.SendVerifyCodeResp{}, nil // super code
		case constant.VerifyMail:
		default:
			return nil, errs.ErrInternalServer.WrapMsg("email verification code is not enabled")
		}
	}

	if req.AreaCode != "" {
		switch o.conf.Phone.Use {
		case constant.VerifySuperCode:
			return &chat.SendVerifyCodeResp{}, nil // super code
		case constant.VerifyALi:
		default:
			return nil, errs.ErrInternalServer.WrapMsg("phone verification code is not enabled")
		}
	}

	isEmail := req.Email != ""
	code, err := randomNumericCode(o.Code.Len)
	if err != nil {
		return nil, errs.Wrap(err)
	}
	var (
		account  string
		sendCode func() error
	)
	if isEmail {
		if o.Mail == nil {
			return nil, errs.ErrInternalServer.WrapMsg("email verification code provider is not configured")
		}
		sendCode = func() error {
			return o.Mail.SendMail(ctx, req.Email, code)
		}
		account = req.Email
	} else {
		if o.SMS == nil {
			return nil, errs.ErrInternalServer.WrapMsg("phone verification code provider is not configured")
		}
		sendCode = func() error {
			return o.SMS.SendCode(ctx, req.AreaCode, req.PhoneNumber, code)
		}
		account = o.verifyCodeJoin(req.AreaCode, req.PhoneNumber)
	}
	now := time.Now()
	if o.Code.MaxCount <= 0 || o.Code.MaxCount > 1000 || o.Code.UintTime <= 0 {
		return nil, errs.ErrInternalServer.WrapMsg("verification code send limit is not configured correctly")
	}
	reservationID, err := randomReservationID()
	if err != nil {
		return nil, errs.Wrap(err)
	}
	platformName := constantpb.PlatformIDToName(int(req.Platform))
	if platformName == "" {
		platformName = fmt.Sprintf("platform:%d", req.Platform)
	}
	vc := &chatdb.VerifyCode{
		Account:    account,
		Code:       code,
		Platform:   platformName,
		Duration:   uint(o.Code.ValidTime / time.Second),
		Count:      0,
		Used:       false,
		UsedFor:    int(req.UsedFor),
		CreateTime: now,
	}
	reserved, err := reserveAndSendVerifyCode(ctx, o.Database, vc, o.Code.UintTime, o.Code.MaxCount, reservationID, sendCode)
	if err != nil {
		return nil, err
	}
	if !reserved {
		return nil, eerrs.ErrVerifyCodeSendFrequently.Wrap()
	}
	log.ZDebug(ctx, "send code success", "account", account, "platform", platformName)
	return &chat.SendVerifyCodeResp{}, nil
}

func (o *chatSvr) verifyCode(ctx context.Context, account string, verifyCode string, type_ verifyType) (string, error) {
	if verifyCode == "" {
		return "", errs.ErrArgs.WrapMsg("verify code is empty")
	}
	switch type_ {
	case phone:
		switch o.conf.Phone.Use {
		case constant.VerifySuperCode:
			if o.Code.SuperCode != verifyCode {
				return "", eerrs.ErrVerifyCodeNotMatch.Wrap()
			}
			return "", nil
		case constant.VerifyALi:
		default:
			return "", errs.ErrInternalServer.WrapMsg("phone verification code is not enabled", "use", o.conf.Phone.Use)
		}
	case mail:
		switch o.conf.Mail.Use {
		case constant.VerifySuperCode:
			if o.Code.SuperCode != verifyCode {
				return "", eerrs.ErrVerifyCodeNotMatch.Wrap()
			}
			return "", nil
		case constant.VerifyMail:
		default:
			return "", errs.ErrInternalServer.WrapMsg("email verification code is not enabled")
		}
	}

	last, err := o.Database.TakeLastVerifyCode(ctx, account)
	if err != nil {
		if dbutil.IsDBNotFound(err) {
			return "", eerrs.ErrVerifyCodeExpired.Wrap()
		}
		return "", err
	}
	n := o.Code.ValidCount
	if err := o.checkVerifyCodeAttempt(ctx, last, verifyCode, n, ""); err != nil {
		return last.ID, err
	}
	if n > 0 {
		nonceBytes := make([]byte, 16)
		if _, err := io.ReadFull(cryptorand.Reader, nonceBytes); err != nil {
			return last.ID, errs.Wrap(err)
		}
		ok, err := o.Database.TryAcceptVerifyCode(ctx, last.ID, verifyCode, n, hex.EncodeToString(nonceBytes))
		if err != nil {
			return last.ID, err
		}
		if !ok {
			return last.ID, eerrs.ErrVerifyCodeMaxCount.Wrap()
		}
	}
	return last.ID, nil
}

// checkVerifyCodeAttempt applies the rules every code check shares: expiry, one use, and at most n
// attempts (n < 1 counts none). A wrong code uses up one attempt. A code already consumed for
// `operation` (non-empty) passes again, so that one operation can be retried.
func (o *chatSvr) checkVerifyCodeAttempt(ctx context.Context, last *chatdb.VerifyCode, code string, n int, operation string) error {
	if operation != "" && last.Used && last.ConsumedOperation == operation {
		if subtle.ConstantTimeCompare([]byte(last.Code), []byte(code)) != 1 {
			return eerrs.ErrVerifyCodeNotMatch.Wrap()
		}
		return nil
	}
	if last.CreateTime.Unix()+int64(last.Duration) < time.Now().Unix() {
		return eerrs.ErrVerifyCodeExpired.Wrap()
	}
	if last.Used {
		return eerrs.ErrVerifyCodeUsed.Wrap()
	}
	if n > 0 && last.Count >= n {
		return eerrs.ErrVerifyCodeMaxCount.Wrap()
	}
	if subtle.ConstantTimeCompare([]byte(last.Code), []byte(code)) == 1 {
		return nil
	}
	if n > 0 {
		ok, err := o.Database.TryIncrementVerifyCodeAttempt(ctx, last.ID, n)
		if err != nil {
			return err
		}
		if !ok {
			return eerrs.ErrVerifyCodeMaxCount.Wrap()
		}
	}
	return eerrs.ErrVerifyCodeNotMatch.Wrap()
}

func (o *chatSvr) VerifyCode(ctx context.Context, req *chat.VerifyCodeReq) (*chat.VerifyCodeResp, error) {
	var account string
	if req.PhoneNumber != "" {
		account = o.verifyCodeJoin(req.AreaCode, req.PhoneNumber)
		if _, err := o.verifyCode(ctx, account, req.VerifyCode, phone); err != nil {
			return nil, err
		}
	} else {
		account = req.Email
		if _, err := o.verifyCode(ctx, account, req.VerifyCode, mail); err != nil {
			return nil, err
		}
	}

	return &chat.VerifyCodeResp{}, nil
}

func (o *chatSvr) genUserID() string {
	const l = 10
	data := make([]byte, l)
	rand.Read(data)
	chars := []byte("0123456789")
	for i := 0; i < len(data); i++ {
		if i == 0 {
			data[i] = chars[1:][data[i]%9]
		} else {
			data[i] = chars[data[i]%10]
		}
	}
	return string(data)
}

func randomNumericCode(length int) (string, error) {
	if length < 1 || length > 32 {
		return "", fmt.Errorf("invalid verification code length")
	}
	const digits = "0123456789"
	code := make([]byte, length)
	limit := big.NewInt(250) // largest multiple of ten below 256
	for i := range code {
		for {
			n, err := cryptorand.Int(cryptorand.Reader, big.NewInt(256))
			if err != nil {
				return "", err
			}
			if n.Cmp(limit) >= 0 {
				continue
			}
			code[i] = digits[n.Int64()%10]
			break
		}
	}
	return string(code), nil
}

func randomReservationID() (string, error) {
	b := make([]byte, 16)
	if _, err := io.ReadFull(cryptorand.Reader, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (o *chatSvr) RegisterUser(ctx context.Context, req *chat.RegisterUserReq) (*chat.RegisterUserResp, error) {
	isAdmin, err := o.Admin.CheckNilOrAdmin(ctx)
	ctx = o.WithAdminUser(ctx)
	if err != nil {
		return nil, err
	}
	if err = o.checkRegisterInfo(ctx, req.User, isAdmin); err != nil {
		return nil, err
	}
	var usedInvitationCode bool
	if !isAdmin {
		if !o.AllowRegister {
			return nil, errs.ErrNoPermission.WrapMsg("register user is disabled")
		}
		if req.User.UserID != "" {
			return nil, errs.ErrNoPermission.WrapMsg("only admin can set user id")
		}
		if err := o.Admin.CheckRegister(ctx, req.Ip); err != nil {
			return nil, err
		}
		conf, err := o.Admin.GetConfig(ctx)
		if err != nil {
			return nil, err
		}
		if val := conf[constant.NeedInvitationCodeRegisterConfigKey]; datautil.Contain(strings.ToLower(val), "1", "true", "yes") {
			usedInvitationCode = true
			if req.InvitationCode == "" {
				return nil, errs.ErrArgs.WrapMsg("invitation code is empty")
			}
			if err := o.Admin.CheckInvitationCode(ctx, req.InvitationCode); err != nil {
				return nil, err
			}
		}
		if req.User.Email == "" {
			if _, err := o.verifyCode(ctx, o.verifyCodeJoin(req.User.AreaCode, req.User.PhoneNumber), req.VerifyCode, phone); err != nil {
				return nil, err
			}
		} else {
			if _, err := o.verifyCode(ctx, req.User.Email, req.VerifyCode, mail); err != nil {
				return nil, err
			}
		}
	}
	if req.User.UserID == "" {
		for i := 0; i < 20; i++ {
			userID := o.genUserID()
			_, err := o.Database.GetUser(ctx, userID)
			if err == nil {
				continue
			} else if dbutil.IsDBNotFound(err) {
				req.User.UserID = userID
				break
			} else {
				return nil, err
			}
		}
		if req.User.UserID == "" {
			return nil, errs.ErrInternalServer.WrapMsg("gen user id failed")
		}
	} else {
		_, err := o.Database.GetUser(ctx, req.User.UserID)
		if err == nil {
			return nil, errs.ErrArgs.WrapMsg("appoint user id already register")
		} else if !dbutil.IsDBNotFound(err) {
			return nil, err
		}
	}
	var (
		credentials  []*chatdb.Credential
		registerType int32
	)

	if req.User.PhoneNumber != "" {
		registerType = constant.PhoneRegister
		credentials = append(credentials, &chatdb.Credential{
			UserID:      req.User.UserID,
			Account:     BuildCredentialPhone(req.User.AreaCode, req.User.PhoneNumber),
			Type:        constant.CredentialPhone,
			AllowChange: true,
		})
	}

	if req.User.Account != "" {
		credentials = append(credentials, &chatdb.Credential{
			UserID:      req.User.UserID,
			Account:     req.User.Account,
			Type:        constant.CredentialAccount,
			AllowChange: true,
		})
		registerType = constant.AccountRegister
	}

	if req.User.Email != "" {
		registerType = constant.EmailRegister
		credentials = append(credentials, &chatdb.Credential{
			UserID:      req.User.UserID,
			Account:     req.User.Email,
			Type:        constant.CredentialEmail,
			AllowChange: true,
		})
	}
	register := &chatdb.Register{
		UserID:      req.User.UserID,
		DeviceID:    req.DeviceID,
		IP:          req.Ip,
		Platform:    constantpb.PlatformID2Name[int(req.Platform)],
		AccountType: "",
		Mode:        constant.UserMode,
		CreateTime:  time.Now(),
	}
	account := &chatdb.Account{
		UserID:         req.User.UserID,
		Password:       req.User.Password,
		OperatorUserID: mcontext.GetOpUserID(ctx),
		ChangeTime:     register.CreateTime,
		CreateTime:     register.CreateTime,
	}

	attribute := &chatdb.Attribute{
		UserID:         req.User.UserID,
		Account:        req.User.Account,
		PhoneNumber:    req.User.PhoneNumber,
		AreaCode:       req.User.AreaCode,
		Email:          req.User.Email,
		Nickname:       req.User.Nickname,
		FaceURL:        req.User.FaceURL,
		Gender:         req.User.Gender,
		BirthTime:      time.UnixMilli(req.User.Birth),
		ChangeTime:     register.CreateTime,
		CreateTime:     register.CreateTime,
		AllowVibration: constant.DefaultAllowVibration,
		AllowBeep:      constant.DefaultAllowBeep,
		AllowAddFriend: constant.DefaultAllowAddFriend,
		RegisterType:   registerType,
	}
	if err := o.Database.RegisterUser(ctx, register, account, attribute, credentials); err != nil {
		return nil, err
	}
	if usedInvitationCode {
		if err := o.Admin.UseInvitationCode(ctx, req.User.UserID, req.InvitationCode); err != nil {
			log.ZError(ctx, "UseInvitationCode", err, "userID", req.User.UserID, "invitationCode", req.InvitationCode)
		}
	}
	var resp chat.RegisterUserResp
	if req.AutoLogin {
		chatToken, err := o.Admin.CreateToken(ctx, req.User.UserID, constant.NormalUser, constantpb.NormalToken)
		if err == nil {
			resp.ChatToken = chatToken.Token
		} else {
			log.ZError(ctx, "Admin CreateToken Failed", err, "userID", req.User.UserID, "platform", req.Platform)
		}
	}
	resp.UserID = req.User.UserID
	return &resp, nil
}

func (o *chatSvr) Login(ctx context.Context, req *chat.LoginReq) (*chat.LoginResp, error) {
	resp := &chat.LoginResp{}
	if req.Password == "" && req.VerifyCode == "" {
		return nil, errs.ErrArgs.WrapMsg("password or code must be set")
	}
	var (
		err        error
		credential *chatdb.Credential
		acc        string
	)

	switch {
	case req.Account != "":
		acc = req.Account
	case req.PhoneNumber != "":
		if req.AreaCode == "" {
			return nil, errs.ErrArgs.WrapMsg("area code must")
		}
		if !strings.HasPrefix(req.AreaCode, "+") {
			req.AreaCode = "+" + req.AreaCode
		}
		if _, err := strconv.ParseUint(req.AreaCode[1:], 10, 64); err != nil {
			return nil, errs.ErrArgs.WrapMsg("area code must be number")
		}
		acc = BuildCredentialPhone(req.AreaCode, req.PhoneNumber)
	case req.Email != "":
		acc = req.Email
	default:
		return nil, errs.ErrArgs.WrapMsg("account or phone number or email must be set")
	}
	// A password sign-in checks the address first, before the account is looked up, and the
	// account once it is known.
	if req.Password != "" {
		if err := loginlimit.Locked(ctx, o.loginLimit, "", req.Ip); err != nil {
			return nil, err
		}
	}
	credential, err = o.Database.TakeCredentialByAccount(ctx, acc)
	if err != nil {
		if dbutil.IsDBNotFound(err) {
			notFound := eerrs.ErrAccountNotFound.WrapMsg("user unregistered")
			if req.Password != "" {
				// Guessing accounts from one address counts against that address.
				return nil, loginlimit.Failed(ctx, o.loginLimit, "", req.Ip, notFound)
			}
			return nil, notFound
		}
		return nil, err
	}
	if err := o.Admin.CheckLogin(ctx, credential.UserID, req.Ip); err != nil {
		return nil, err
	}
	var verifyCodeID *string
	if req.Password == "" {
		var (
			id string
		)

		if req.Email == "" {
			account := o.verifyCodeJoin(req.AreaCode, req.PhoneNumber)
			id, err = o.verifyCode(ctx, account, req.VerifyCode, phone)
			if err != nil {
				return nil, err
			}
		} else {
			account := req.Email
			id, err = o.verifyCode(ctx, account, req.VerifyCode, mail)
			if err != nil {
				return nil, err
			}
		}

		if id != "" {
			verifyCodeID = &id
		}
	} else {
		// While locked, even the right password is refused, so guessing learns nothing.
		if err := loginlimit.Locked(ctx, o.loginLimit, credential.UserID, ""); err != nil {
			return nil, err
		}
		account, err := o.Database.TakeAccount(ctx, credential.UserID)
		if err != nil {
			return nil, err
		}
		if !password.Verify(account.Password, req.Password) {
			return nil, loginlimit.Failed(ctx, o.loginLimit, credential.UserID, req.Ip, eerrs.ErrPassword.Wrap())
		}
		loginlimit.Succeeded(ctx, o.loginLimit, credential.UserID)
	}
	twoStepCodeID, err := o.loginTwoStep(ctx, credential.UserID, req)
	if err != nil {
		return nil, err
	}
	// An account with encryption lets a new sign-in in only once one of its devices approves it
	// (E2EESessionApprove): until then the token reaches the approval routes alone, and a pending
	// deletion is called off by the approval, not by a password.
	approval, err := o.signInNeedsApproval(ctx, credential.UserID)
	if err != nil {
		return nil, err
	}
	if !approval {
		canceled, err := o.pendingDeletion(ctx, credential.UserID)
		if err != nil {
			return nil, err
		}
		resp.DeletionCanceled = canceled
	}
	// admin-rpc creates the token pending in one write: it is never a normal token, not even for
	// a moment, before the approval.
	state := int32(constantpb.NormalToken)
	if approval {
		state = constant.PendingChatToken
	}
	chatToken, err := o.Admin.CreateToken(ctx, credential.UserID, constant.NormalUser, state)
	if err != nil {
		return nil, err
	}
	resp.ApprovalRequired = approval
	record := &chatdb.UserLoginRecord{
		UserID:    credential.UserID,
		LoginTime: time.Now(),
		IP:        req.Ip,
		DeviceID:  req.DeviceID,
		Platform:  constantpb.PlatformIDToName(int(req.Platform)),
	}
	if err := o.Database.LoginRecord(ctx, record, verifyCodeID); err != nil {
		return nil, err
	}
	if verifyCodeID != nil {
		if err := o.Database.DelVerifyCode(ctx, *verifyCodeID); err != nil {
			return nil, err
		}
	}
	if twoStepCodeID != "" {
		if err := o.Database.DelVerifyCode(ctx, twoStepCodeID); err != nil {
			return nil, err
		}
	}
	resp.UserID = credential.UserID
	resp.ChatToken = chatToken.Token
	return resp, nil
}
