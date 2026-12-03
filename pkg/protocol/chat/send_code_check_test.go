package chat

import (
	"testing"

	"github.com/openimsdk/chat/pkg/common/constant"
)

func TestSendVerifyCodeReqAcceptsEveryPurpose(t *testing.T) {
	for used := constant.VerificationCodeForRegister; used <= constant.VerificationCodeForEncryptionReset; used++ {
		req := &SendVerifyCodeReq{UsedFor: int32(used), Email: "a@example.com"}
		if err := req.Check(); err != nil {
			t.Fatalf("usedFor %d refused: %v", used, err)
		}
	}
	if err := (&SendVerifyCodeReq{UsedFor: constant.VerificationCodeForEncryptionReset + 1, Email: "a@example.com"}).Check(); err == nil {
		t.Fatal("unknown usedFor accepted")
	}
}
