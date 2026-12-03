package chat

import (
	"encoding/binary"
	"encoding/hex"
	"github.com/openimsdk/tools/errs"
	"strings"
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

// Pairing signals carry the commit-then-reveal handshake behind the six-digit
// check code: the new device broadcasts a hash of its request (offer), one
// trusted device answers with a random nonce, then the new device reveals the
// request to that device only.
func (r *E2EEDevicePairSignalReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || r.DeviceID == r.ToDeviceID {
		return errs.ErrArgs.WrapMsg("invalid pairing signal device")
	}
	session, err := hex.DecodeString(r.SessionID)
	if err != nil || len(session) != 32 || r.SessionID != strings.ToLower(r.SessionID) {
		return errs.ErrArgs.WrapMsg("invalid pairing signal session")
	}
	var valid bool
	switch r.Kind {
	case "offer":
		valid = r.ToDeviceID == "" && len(r.Payload) == 32
	case "nonce":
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
