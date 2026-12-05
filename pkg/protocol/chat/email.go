package chat

import "strings"

// NormalizeEmail is how an email is kept and looked up: without the spaces a
// keyboard or paste adds, and in lower case, as mail is delivered. Someone who
// registered name@mail.com and types Name@Mail.com means the same account.
// tools/email-lowercase brings rows stored before this in line with it.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// NormalizeEmails puts the emails a request carries in the form they are kept
// in. The chat service calls it for every request before its handler runs, so
// a request that carries an email is listed here rather than in its handler.
func NormalizeEmails(req any) {
	switch r := req.(type) {
	case *SendVerifyCodeReq:
		r.Email = NormalizeEmail(r.Email)
	case *VerifyCodeReq:
		r.Email = NormalizeEmail(r.Email)
	case *ResetPasswordReq:
		r.Email = NormalizeEmail(r.Email)
	case *FindUserByContactReq:
		r.Email = NormalizeEmail(r.Email)
	case *E2EEAccountResetReq:
		r.Email = NormalizeEmail(r.Email)
	case *LoginReq:
		r.Email = NormalizeEmail(r.Email)
		// An account name is kept as typed; one that is an email is kept as an email.
		if strings.Contains(r.Account, "@") {
			r.Account = NormalizeEmail(r.Account)
		}
	case *UpdateUserInfoReq:
		if r.Email != nil {
			r.Email.Value = NormalizeEmail(r.Email.Value)
		}
	case *RegisterUserReq:
		r.User.normalizeEmail()
	case *AddUserAccountReq:
		r.User.normalizeEmail()
	case *CheckUserExistReq:
		r.User.normalizeEmail()
	}
}

func (u *RegisterUserInfo) normalizeEmail() {
	if u != nil {
		u.Email = NormalizeEmail(u.Email)
	}
}
