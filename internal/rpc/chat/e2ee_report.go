package chat

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/errs"
)

var errE2EEReportEnvelope = errors.New("invalid encrypted message report envelope")

// e2eeEnvelope is a group-key message as OpenIM carries it (design §5, envelope.ts).
type e2eeEnvelope struct {
	Format         int    `json:"e2ee"`
	ConversationID string `json:"c"`
	Version        int64  `json:"v"`
	Nonce          string `json:"n"`
	Ciphertext     string `json:"ct"`
	Signature      string `json:"s"`
	DeviceID       string `json:"d"`
}

// openE2EEReportedMessage checks the sending device's signature on the envelope and opens it with
// the group key, the same construction as group_key.rs (encrypt_message / decrypt_message).
func openE2EEReportedMessage(req *chatpb.E2EEReportSubmitReq, dsk, groupKey []byte) ([]byte, error) {
	var envelope e2eeEnvelope
	decoder := json.NewDecoder(bytes.NewReader(req.Envelope))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil || decoder.More() {
		return nil, errE2EEReportEnvelope
	}
	if envelope.Format != 2 || envelope.ConversationID != req.ConversationID || envelope.Version != req.KeyVersion || envelope.DeviceID != req.SenderDeviceID {
		return nil, errE2EEReportEnvelope
	}
	nonce, err1 := base64.StdEncoding.DecodeString(envelope.Nonce)
	ciphertext, err2 := base64.StdEncoding.DecodeString(envelope.Ciphertext)
	signature, err3 := base64.StdEncoding.DecodeString(envelope.Signature)
	if err1 != nil || err2 != nil || err3 != nil || len(nonce) != 12 || len(ciphertext) < 16 || len(signature) != ed25519.SignatureSize ||
		len(dsk) != ed25519.PublicKeySize || len(groupKey) != e2eeKeySize {
		return nil, errE2EEReportEnvelope
	}
	aad, err := e2eeContext("xim/msg/v2", []byte(req.ConversationID), binary.BigEndian.AppendUint64(nil, uint64(req.KeyVersion)),
		[]byte(req.SenderUserID), []byte(req.SenderDeviceID), []byte(req.MessageID))
	if err != nil {
		return nil, errE2EEReportEnvelope
	}
	signed := binary.BigEndian.AppendUint32([]byte("xim/msg-sig/v2"), uint32(len(aad)))
	signed = append(append(append(signed, aad...), nonce...), ciphertext...)
	if !ed25519.Verify(dsk, signed, signature) {
		return nil, errE2EEReportEnvelope
	}
	// Hkdf::new(None, group_key) in Rust: an all-zero salt.
	prk, err := hkdf.Extract(sha256.New, groupKey, nil)
	if err != nil {
		return nil, errE2EEReportEnvelope
	}
	key, err := hkdf.Expand(sha256.New, prk, "xim/msg-key/v2", 32)
	clear(prk)
	if err != nil {
		return nil, errE2EEReportEnvelope
	}
	block, err := aes.NewCipher(key)
	clear(key)
	if err != nil {
		return nil, errE2EEReportEnvelope
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errE2EEReportEnvelope
	}
	plaintext, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, errE2EEReportEnvelope
	}
	var payload struct {
		Version int    `json:"v"`
		ID      string `json:"id"`
	}
	if json.Unmarshal(plaintext, &payload) != nil || payload.Version != 1 || payload.ID != req.MessageID {
		return nil, errE2EEReportEnvelope
	}
	return plaintext, nil
}

// E2EEReportSubmit stores a reported message only after proving it: the sender's device signed
// the envelope, and the platform audit key opens it to a body carrying the reported message ID.
// The reporter must still be a member of the conversation.
func (o *chatSvr) E2EEReportSubmit(ctx context.Context, req *chatpb.E2EEReportSubmitReq) (*chatpb.E2EEReportSubmitResp, error) {
	actor, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err = req.Check(); err != nil {
		return nil, err
	}
	if err = o.e2ee.CheckActiveDevice(ctx, actor, req.DeviceID); err != nil {
		return nil, err
	}
	allowed, err := o.e2eeCache.ReserveReport(ctx, actor)
	if err != nil || !allowed {
		return nil, eerrs.ErrRetryLater
	}
	if _, err = o.e2eeIM.members(ctx, actor, req.ConversationID); err != nil {
		return nil, err
	}
	devices, err := o.e2ee.FindDevices(ctx, []string{req.SenderUserID})
	if err != nil {
		return nil, err
	}
	var dsk []byte
	for _, device := range devices {
		// Revocation disables new messages, not proof of an earlier signed message.
		if device.UserID == req.SenderUserID && device.DeviceID == req.SenderDeviceID {
			dsk = device.DSKPublicKey
			break
		}
	}
	keys, err := o.groupKeys.GroupKeys(ctx, req.ConversationID, []int64{req.KeyVersion})
	if err != nil {
		return nil, err
	}
	if len(keys) != 1 || dsk == nil {
		return nil, errs.ErrArgs.WrapMsg("invalid encrypted message report proof")
	}
	groupKey, err := o.audit.open(keys[0])
	if err != nil {
		return nil, errs.ErrArgs.WrapMsg("encrypted message report cannot be opened")
	}
	payload, err := openE2EEReportedMessage(req, dsk, groupKey)
	clear(groupKey)
	if err != nil {
		return nil, errs.ErrArgs.WrapMsg("invalid encrypted message report proof")
	}
	identity, _ := json.Marshal([]any{actor, req.ConversationID, req.KeyVersion, req.MessageID, req.SenderUserID, req.SenderDeviceID, req.Reason})
	hash := sha256.Sum256(identity)
	report := chatdb.E2EEReport{
		ID: hex.EncodeToString(hash[:]), Reporter: actor, ConversationID: req.ConversationID, KeyVersion: req.KeyVersion, MessageID: req.MessageID,
		SenderUserID: req.SenderUserID, SenderDeviceID: req.SenderDeviceID, Reason: req.Reason, Envelope: req.Envelope, DSKPublicKey: dsk,
		Payload: payload, CreatedAt: time.Now().UTC(),
	}
	if err = o.e2ee.PutReport(ctx, report); err != nil {
		return nil, err
	}
	return &chatpb.E2EEReportSubmitResp{ReportID: report.ID}, nil
}
