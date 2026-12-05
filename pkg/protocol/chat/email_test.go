package chat

import (
	"testing"

	"github.com/openimsdk/protocol/wrapperspb"
)

func TestNormalizeEmailIgnoresCaseAndSpaces(t *testing.T) {
	for in, want := range map[string]string{
		"1234567@QQ.COM":     "1234567@qq.com",
		"  Name@Mail.com \n": "name@mail.com",
		"":                   "",
	} {
		if got := NormalizeEmail(in); got != want {
			t.Errorf("NormalizeEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeEmailsCoversEveryRequestWithAnEmail(t *testing.T) {
	const typed, kept = " Name@Mail.com", "name@mail.com"
	login := &LoginReq{Email: typed, Account: typed}
	name := &LoginReq{Account: "Some Name"}
	update := &UpdateUserInfoReq{Email: wrapperspb.String(typed)}
	register := &RegisterUserReq{User: &RegisterUserInfo{Email: typed}}
	add := &AddUserAccountReq{User: &RegisterUserInfo{Email: typed}}
	exist := &CheckUserExistReq{User: &RegisterUserInfo{Email: typed}}
	send := &SendVerifyCodeReq{Email: typed}
	verify := &VerifyCodeReq{Email: typed}
	reset := &ResetPasswordReq{Email: typed}
	find := &FindUserByContactReq{Email: typed}
	e2ee := &E2EEAccountResetReq{Email: typed}
	for _, req := range []any{login, name, update, register, add, exist, send, verify, reset, find, e2ee, &RegisterUserReq{}, &UpdateUserInfoReq{}} {
		NormalizeEmails(req)
	}
	for what, got := range map[string]string{
		"login email": login.Email, "login account": login.Account, "update": update.Email.Value,
		"register": register.User.Email, "add": add.User.Email, "exist": exist.User.Email,
		"send": send.Email, "verify": verify.Email, "reset": reset.Email, "find": find.Email, "e2ee reset": e2ee.Email,
	} {
		if got != kept {
			t.Errorf("%s: %q, want %q", what, got, kept)
		}
	}
	if name.Account != "Some Name" {
		t.Errorf("an account name changed: %q", name.Account)
	}
}
