package chat

import (
	"strings"
	"unicode/utf8"

	"github.com/openimsdk/tools/errs"
)

// E2EEMaxReportEnvelope matches the custom-content limit of one encrypted message.
const E2EEMaxReportEnvelope = 1 << 20

func (r *E2EEReportSubmitReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || !validE2EEConversation(r.ConversationID) || r.KeyVersion < 1 || r.KeyVersion > 9007199254740991 ||
		r.MessageID == "" || len(r.MessageID) > 256 || !validE2EEID(r.SenderUserID) || !validE2EEID(r.SenderDeviceID) ||
		len(r.Envelope) == 0 || len(r.Envelope) > E2EEMaxReportEnvelope || strings.TrimSpace(r.Reason) == "" || len(r.Reason) > 2000 || !utf8.ValidString(r.Reason) {
		return errs.ErrArgs.WrapMsg("invalid encrypted report")
	}
	return nil
}

func (r *E2EEReportSubmitReq) Format() any {
	return map[string]any{"envelopeBytes": len(r.GetEnvelope()), "reasonBytes": len(r.GetReason())}
}
