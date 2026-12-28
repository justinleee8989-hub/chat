package chat

import (
	"strings"

	"github.com/openimsdk/tools/errs"
)

// Limits for the group-key endpoints. A copy is ephemeral public(32) ‖ AES-GCM(32-byte key) ‖ tag(16).
const (
	E2EEGroupKeyCopySize  = 80
	E2EEGroupKeyMaxCopies = 500
	// A new version carries one copy per member in one request, so this is the largest encrypted group.
	E2EEGroupKeyMaxMembers = E2EEGroupKeyMaxCopies
	E2EEGroupKeyMaxPage    = 200
	E2EEAccountSealedMax   = 64 * 1024
	E2EEAuditReasonMax     = 1000
	e2eeKeyPublicSize      = 32
	e2eeKeySignatureSize   = 64
)

func validE2EEConversation(id string) bool {
	return validE2EEID(id) && (strings.HasPrefix(id, "sg_") || strings.HasPrefix(id, "si_"))
}

func (a *E2EEAEK) valid() bool {
	return a != nil && a.Version >= 1 && len(a.Public) == e2eeKeyPublicSize && len(a.Signature) == e2eeKeySignatureSize
}

func (c *E2EEGroupKeyCopy) valid(conversationID string) bool {
	return c != nil && c.ConversationID == conversationID && validE2EEID(c.UserID) && c.Version >= 1 && c.AekVersion >= 1 && len(c.Wrap) == E2EEGroupKeyCopySize
}

func (r *E2EEKeyAccountSetReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || len(r.SskPublic) != e2eeKeyPublicSize || !r.Aek.valid() || len(r.Sealed) < 64 || len(r.Sealed) > E2EEAccountSealedMax {
		return errs.ErrArgs.WrapMsg("invalid account key")
	}
	return nil
}

func (r *E2EEKeyAccountPublicReq) Check() error {
	if r == nil || len(r.UserIDs) == 0 || len(r.UserIDs) > E2EEGroupKeyMaxPage {
		return errs.ErrArgs.WrapMsg("invalid user list")
	}
	for _, id := range r.UserIDs {
		if !validE2EEID(id) {
			return errs.ErrArgs.WrapMsg("invalid user list")
		}
	}
	return nil
}

func checkCopies(conversationID string, copies []*E2EEGroupKeyCopy, max int) error {
	if len(copies) == 0 || len(copies) > max {
		return errs.ErrArgs.WrapMsg("invalid group key copies")
	}
	for _, c := range copies {
		if !c.valid(conversationID) {
			return errs.ErrArgs.WrapMsg("invalid group key copy")
		}
	}
	return nil
}

func (r *E2EEKeyGroupPutReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || !validE2EEConversation(r.ConversationID) || r.Version < 1 || r.AuditKeyVersion < 1 || len(r.AuditWrap) != E2EEGroupKeyCopySize {
		return errs.ErrArgs.WrapMsg("invalid group key")
	}
	// Every new version commits to its key (HMAC-SHA256, 32 bytes): see E2EEKeyGroupPut.
	if len(r.KeyCommitment) != 32 {
		return errs.ErrArgs.WrapMsg("invalid group key commitment")
	}
	switch r.Reason {
	case "create", "remove", "revoke":
	default:
		return errs.ErrArgs.WrapMsg("invalid group key reason")
	}
	if (r.Version == 1) != (r.Reason == "create") {
		return errs.ErrArgs.WrapMsg("invalid group key reason")
	}
	if err := checkCopies(r.ConversationID, r.Copies, E2EEGroupKeyMaxCopies); err != nil {
		return err
	}
	for _, c := range r.Copies {
		if c.Version != r.Version {
			return errs.ErrArgs.WrapMsg("invalid group key copy version")
		}
	}
	return nil
}

func (r *E2EEKeyGroupAddReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || !validE2EEConversation(r.ConversationID) {
		return errs.ErrArgs.WrapMsg("invalid group key copies")
	}
	return checkCopies(r.ConversationID, r.Copies, E2EEGroupKeyMaxCopies)
}

func (r *E2EEKeyGroupListReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || r.Limit < 0 || r.Limit > E2EEGroupKeyMaxPage ||
		(r.ConversationID != "" && (!validE2EEConversation(r.ConversationID) || r.After != "")) || len(r.After) > E2EEMaxIDLength {
		return errs.ErrArgs.WrapMsg("invalid group key list")
	}
	return nil
}

func (r *E2EEKeyGroupStateReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || !validE2EEConversation(r.ConversationID) {
		return errs.ErrArgs.WrapMsg("invalid group key state")
	}
	return nil
}

func (r *E2EEAuditCreateReq) Check() error {
	if r == nil || !validE2EEConversation(r.ConversationID) || r.From <= 0 || r.To < r.From || strings.TrimSpace(r.Reason) == "" || len(r.Reason) > E2EEAuditReasonMax {
		return errs.ErrArgs.WrapMsg("invalid audit request")
	}
	return nil
}

func (r *E2EEAuditReviewReq) Check() error {
	if r == nil || !validE2EEID(r.RequestID) {
		return errs.ErrArgs.WrapMsg("invalid audit request")
	}
	return nil
}

func (r *E2EEAuditDecryptReq) Check() error {
	if r == nil || !validE2EEID(r.RequestID) {
		return errs.ErrArgs.WrapMsg("invalid audit request")
	}
	return nil
}

func (r *E2EEAccountResetReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || len(r.SskPublic) != e2eeKeyPublicSize || !r.Aek.valid() || len(r.Sealed) < 64 || len(r.Sealed) > E2EEAccountSealedMax ||
		len(r.VerifyCode) < 4 || len(r.VerifyCode) > 16 || (r.Email == "") == (r.PhoneNumber == "") {
		return errs.ErrArgs.WrapMsg("invalid encryption account reset")
	}
	return nil
}

// Format leaves out the verification code and the account's email or phone number.
func (r *E2EEAccountResetReq) Format() any {
	return map[string]any{"deviceID": r.GetDeviceID(), "aekVersion": r.GetAek().GetVersion(), "sealedBytes": len(r.GetSealed()), "byEmail": r.GetEmail() != ""}
}
