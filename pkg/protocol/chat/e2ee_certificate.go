package chat

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"

	"github.com/openimsdk/tools/errs"
)

const (
	e2eeDeviceCertificateV1 = "xim/device-cert/v1\x00"
	e2eeRevocationV1        = "xim/device-revoke/v1\x00"
)

func appendE2EEIdentity(data []byte, domain, userID, deviceID string) []byte {
	data = append(data, domain...)
	data = binary.BigEndian.AppendUint16(data, uint16(len(userID)))
	data = append(data, userID...)
	data = binary.BigEndian.AppendUint16(data, uint16(len(deviceID)))
	return append(data, deviceID...)
}

// E2EEDeviceCertificateBody is the exact binary message signed by the SSK.
// IDs use UTF-8 and two-byte lengths; issuedAt is a Unix timestamp in milliseconds.
func E2EEDeviceCertificateBody(userID, deviceID string, dskPub, encPub []byte, issuedAt int64) ([]byte, error) {
	if !validE2EEID(userID) || !validE2EEID(deviceID) ||
		len(dskPub) != ed25519.PublicKeySize || len(encPub) != 32 || issuedAt <= 0 {
		return nil, errs.ErrArgs.WrapMsg("invalid device certificate fields")
	}
	body := appendE2EEIdentity(nil, e2eeDeviceCertificateV1, userID, deviceID)
	body = append(body, dskPub...)
	body = append(body, encPub...)
	return binary.BigEndian.AppendUint64(body, uint64(issuedAt)), nil
}

// VerifyE2EEDeviceCertificate authenticates the complete registered identity
// against the current SSK before its certificate can be stored or used.
func VerifyE2EEDeviceCertificate(sskPub, cert []byte, userID, deviceID string, dskPub, encPub []byte, issuedAt int64) error {
	body, err := E2EEDeviceCertificateBody(userID, deviceID, dskPub, encPub, issuedAt)
	if err != nil {
		return err
	}
	if len(sskPub) != ed25519.PublicKeySize || len(cert) != len(body)+ed25519.SignatureSize ||
		!bytes.Equal(cert[:len(body)], body) ||
		!ed25519.Verify(ed25519.PublicKey(sskPub), body, cert[len(body):]) {
		return errs.ErrArgs.WrapMsg("invalid device certificate signature")
	}
	return nil
}

func VerifyE2EERevocation(sskPub, signature []byte, userID, deviceID string, createdAt int64) error {
	if !validE2EEID(userID) || !validE2EEID(deviceID) || createdAt <= 0 || len(sskPub) != ed25519.PublicKeySize {
		return errs.ErrArgs.WrapMsg("invalid revocation fields")
	}
	body := appendE2EEIdentity(nil, e2eeRevocationV1, userID, deviceID)
	body = binary.BigEndian.AppendUint64(body, uint64(createdAt))
	if !ed25519.Verify(ed25519.PublicKey(sskPub), body, signature) {
		return errs.ErrArgs.WrapMsg("invalid revocation signature")
	}
	return nil
}
