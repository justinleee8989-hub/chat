package chat

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"github.com/openimsdk/tools/errs"
	"strings"
)

// Pairing notices reach a device as an OpenIM business notice of this key, with
// the data as a JSON string. The pairing inbox keeps the same two fields for a
// device not yet on OpenIM (internal/api/chat/e2ee_pair_inbox.go).
const (
	E2EEPairNoticeKey       = "xim.e2ee.pair"
	E2EEPairSignalNoticeKey = "xim.e2ee.pair.signal"
)

func (r *E2EEDevicePairReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || !validE2EEID(r.RecipientDeviceID) || r.DeviceID == r.RecipientDeviceID || r.KeyVersion < 1 || len(r.Envelope) < 128 || len(r.Envelope) > 16384 {
		return errs.ErrArgs.WrapMsg("invalid pairing envelope")
	}
	nonce, err := hex.DecodeString(r.RequestID)
	if err != nil || len(nonce) != 32 || r.RequestID != strings.ToLower(r.RequestID) || binary.BigEndian.Uint64(r.Envelope[:8]) != uint64(r.KeyVersion) {
		return errs.ErrArgs.WrapMsg("invalid pairing request identity or version")
	}
	return nil
}

func (r *E2EEDevicePairReq) Format() any {
	if r == nil {
		return nil
	}
	return map[string]any{"deviceID": r.DeviceID, "recipientDeviceID": r.RecipientDeviceID, "keyVersion": r.KeyVersion, "envelopeBytes": len(r.Envelope)}
}

// ValidPairSessionID reports whether id names a pairing session: 32 bytes in lower-case hex.
func ValidPairSessionID(id string) bool {
	session, err := hex.DecodeString(id)
	return err == nil && len(session) == 32 && id == strings.ToLower(id)
}

// Pairing signals carry the commit-then-reveal handshake behind the six-digit
// check code: the new device broadcasts a hash of its request (offer), one
// trusted device answers with a random nonce, then the new device reveals the
// request to that device only. A close from that trusted device tells the new
// device its request is void (too many wrong codes, or "not me"). A withdraw,
// broadcast like the offer and carrying the same commitment, tells the trusted
// devices the new device left its confirm page (or was let in) and its request is void.
func (r *E2EEDevicePairSignalReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || r.DeviceID == r.ToDeviceID {
		return errs.ErrArgs.WrapMsg("invalid pairing signal device")
	}
	if !ValidPairSessionID(r.SessionID) {
		return errs.ErrArgs.WrapMsg("invalid pairing signal session")
	}
	var valid bool
	switch r.Kind {
	case "offer", "withdraw":
		valid = r.ToDeviceID == "" && len(r.Payload) == 32
	case "nonce", "close":
		valid = validE2EEID(r.ToDeviceID) && len(r.Payload) == 32
	case "reveal":
		valid = validE2EEID(r.ToDeviceID) && len(r.Payload) > 0 && len(r.Payload) <= 4096
	}
	if !valid {
		return errs.ErrArgs.WrapMsg("invalid pairing signal")
	}
	return nil
}

func (r *E2EEDevicePairSignalReq) Format() any {
	if r == nil {
		return nil
	}
	return map[string]any{"deviceID": r.DeviceID, "toDeviceID": r.ToDeviceID, "kind": r.Kind, "payloadBytes": len(r.Payload)}
}

// NoticeData is the approval as the new device reads it.
func (r *E2EEDevicePairReq) NoticeData(userID string) ([]byte, error) {
	return json.Marshal(struct {
		UserID     string `json:"userID"`
		DeviceID   string `json:"deviceID"`
		RequestID  string `json:"requestID"`
		Envelope   []byte `json:"envelope"`
		KeyVersion int64  `json:"keyVersion"`
	}{userID, r.RecipientDeviceID, r.RequestID, r.Envelope, r.KeyVersion})
}

// NoticeData is the signal as the other device reads it.
func (r *E2EEDevicePairSignalReq) NoticeData(userID string) ([]byte, error) {
	return json.Marshal(struct {
		UserID     string `json:"userID"`
		DeviceID   string `json:"deviceID"`
		ToDeviceID string `json:"toDeviceID"`
		SessionID  string `json:"sessionID"`
		Kind       string `json:"kind"`
		Payload    []byte `json:"payload"`
	}{userID, r.DeviceID, r.ToDeviceID, r.SessionID, r.Kind, r.Payload})
}
