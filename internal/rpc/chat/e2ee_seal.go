package chat

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

// "xim seal v2", the same construction as the client's group_key.rs: an X25519 ephemeral key,
// HKDF-SHA256 (salt = ephemeral ‖ recipient public, info = "xim/seal/v2" ‖ info) to an AES-256
// key and nonce, then AES-256-GCM with info as associated data. Output: ephemeral public ‖ sealed.
// The server only opens audit copies (e2ee_audit.go); tests use sealE2EE to build fixtures.

const (
	e2eeKeySize      = 32
	e2eeSealOverhead = e2eeKeySize + 16
	e2eeMaxField     = 256
)

var errE2EESeal = errors.New("e2ee seal failed")

func e2eeContext(label string, fields ...[]byte) ([]byte, error) {
	out := []byte(label)
	for _, field := range fields {
		if len(field) == 0 || len(field) > e2eeMaxField {
			return nil, errE2EESeal
		}
		out = binary.BigEndian.AppendUint32(out, uint32(len(field)))
		out = append(out, field...)
	}
	return out, nil
}

// e2eeWrapInfo binds a sealed group-key copy to one conversation, key version and recipient
// (a user ID, or "audit") at one recipient key version.
func e2eeWrapInfo(conversationID string, version int64, recipient string, recipientVersion int64) ([]byte, error) {
	if version < 1 || recipientVersion < 1 {
		return nil, errE2EESeal
	}
	return e2eeContext("xim/group-key/v2", []byte(conversationID), binary.BigEndian.AppendUint64(nil, uint64(version)), []byte(recipient), binary.BigEndian.AppendUint64(nil, uint64(recipientVersion)))
}

func e2eeSealKeys(shared, ephemeral, recipient, info []byte) (cipher.AEAD, []byte, error) {
	salt := append(append(make([]byte, 0, 64), ephemeral...), recipient...)
	okm, err := hkdf.Key(sha256.New, shared, salt, "xim/seal/v2"+string(info), 44)
	if err != nil {
		return nil, nil, errE2EESeal
	}
	block, err := aes.NewCipher(okm[:32])
	if err != nil {
		return nil, nil, errE2EESeal
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, errE2EESeal
	}
	return aead, okm[32:], nil
}

func sealE2EEWith(ephemeral *ecdh.PrivateKey, recipientPublic, info, plaintext []byte) ([]byte, error) {
	recipient, err := ecdh.X25519().NewPublicKey(recipientPublic)
	if err != nil {
		return nil, errE2EESeal
	}
	// crypto/ecdh refuses an all-zero shared secret (a low-order recipient key).
	shared, err := ephemeral.ECDH(recipient)
	if err != nil {
		return nil, errE2EESeal
	}
	ephemeralPublic := ephemeral.PublicKey().Bytes()
	aead, nonce, err := e2eeSealKeys(shared, ephemeralPublic, recipientPublic, info)
	if err != nil {
		return nil, err
	}
	return aead.Seal(ephemeralPublic, nonce, plaintext, info), nil
}

func sealE2EE(recipientPublic, info, plaintext []byte) ([]byte, error) {
	ephemeral, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, errE2EESeal
	}
	return sealE2EEWith(ephemeral, recipientPublic, info, plaintext)
}

func openE2EE(secret *ecdh.PrivateKey, info, sealed []byte) ([]byte, error) {
	if len(sealed) < e2eeSealOverhead {
		return nil, errE2EESeal
	}
	ephemeral, err := ecdh.X25519().NewPublicKey(sealed[:e2eeKeySize])
	if err != nil {
		return nil, errE2EESeal
	}
	shared, err := secret.ECDH(ephemeral)
	if err != nil {
		return nil, errE2EESeal
	}
	aead, nonce, err := e2eeSealKeys(shared, sealed[:e2eeKeySize], secret.PublicKey().Bytes(), info)
	if err != nil {
		return nil, err
	}
	plaintext, err := aead.Open(nil, nonce, sealed[e2eeKeySize:], info)
	if err != nil {
		return nil, errE2EESeal
	}
	return plaintext, nil
}

// e2eeAEKStatement is what the account signing key signs for each AEK version (keys_api.rs).
func e2eeAEKStatement(userID string, version int64, public []byte) []byte {
	out := []byte("xim/aek/v2\x00")
	out = binary.BigEndian.AppendUint32(out, uint32(len(userID)))
	out = append(out, userID...)
	out = binary.BigEndian.AppendUint64(out, uint64(version))
	return append(out, public...)
}

func verifyE2EEAEK(sskPublic []byte, userID string, version int64, aekPublic, signature []byte) bool {
	if len(sskPublic) != ed25519.PublicKeySize || len(aekPublic) != e2eeKeySize || len(signature) != ed25519.SignatureSize || version < 1 || userID == "" || len(userID) > e2eeMaxField {
		return false
	}
	return ed25519.Verify(sskPublic, e2eeAEKStatement(userID, version, aekPublic), signature)
}
