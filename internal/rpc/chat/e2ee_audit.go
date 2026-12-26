package chat

import (
	"context"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"time"

	"github.com/openimsdk/chat/pkg/common/config"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/mctx"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
)

// e2eeAuditKeyring is the only code that reads the audit private keys (design §6.10). Moving them
// to a KMS changes this type only.
type e2eeAuditKeyring struct {
	current int64
	keys    map[int64]*ecdh.PrivateKey
}

func newE2EEAuditKeyring(cfg config.E2EEAudit) (*e2eeAuditKeyring, error) {
	ring := &e2eeAuditKeyring{current: cfg.CurrentVersion, keys: map[int64]*ecdh.PrivateKey{}}
	for _, key := range cfg.Keys {
		raw, err := base64.StdEncoding.DecodeString(key.PrivateKey)
		if err != nil || len(raw) != e2eeKeySize || key.Version < 1 {
			return nil, errs.New("e2eeAudit: each key needs a version and a base64 32-byte private key")
		}
		private, err := ecdh.X25519().NewPrivateKey(raw)
		if err != nil {
			return nil, errs.New("e2eeAudit: invalid private key")
		}
		ring.keys[key.Version] = private
	}
	if ring.current != 0 && ring.keys[ring.current] == nil {
		return nil, errs.New("e2eeAudit: currentVersion has no key")
	}
	return ring, nil
}

// currentPublic is the key clients seal new group keys to; version 0 when none is set up.
func (k *e2eeAuditKeyring) currentPublic() (int64, []byte) {
	if k == nil || k.current == 0 {
		return 0, nil
	}
	return k.current, k.keys[k.current].PublicKey().Bytes()
}

func (k *e2eeAuditKeyring) open(key chatdb.E2EEGroupKey) ([]byte, error) {
	if k == nil || k.keys[key.AuditKeyVersion] == nil {
		return nil, errs.ErrRecordNotFound.WrapMsg("audit key version not configured")
	}
	info, err := e2eeWrapInfo(key.ConversationID, key.Version, "audit", key.AuditKeyVersion)
	if err != nil {
		return nil, err
	}
	return openE2EE(k.keys[key.AuditKeyVersion], info, key.AuditWrap)
}

// openPut opens the audit copy of a group key being stored. Only a copy that opens with the
// audit private key, under this conversation, version and audit key version, and holds a
// 32-byte key is accepted: a modified client cannot pass filler of the right length and so
// leave the group out of audits. The caller clears the returned key when done.
func (k *e2eeAuditKeyring) openPut(conversationID string, version, auditKeyVersion int64, auditWrap []byte) ([]byte, error) {
	groupKey, err := k.open(chatdb.E2EEGroupKey{ConversationID: conversationID, Version: version, AuditKeyVersion: auditKeyVersion, AuditWrap: auditWrap})
	if err != nil || len(groupKey) != e2eeKeySize {
		clear(groupKey)
		return nil, errs.ErrArgs.WrapMsg("audit copy does not open")
	}
	return groupKey, nil
}

// e2eeGroupKeyCommitLabel is the message of a group key's commitment.
const e2eeGroupKeyCommitLabel = "xim-group-key-commit-v1"

// groupKeyCommitment is HMAC-SHA256 keyed with the 32-byte group key over the ASCII bytes of
// "xim-group-key-commit-v1" (32 bytes). Members check it against the key in their own copy, and
// the server against the key in the audit copy, so every copy is the same key.
func groupKeyCommitment(groupKey []byte) []byte {
	mac := hmac.New(sha256.New, groupKey)
	mac.Write([]byte(e2eeGroupKeyCommitLabel))
	return mac.Sum(nil)
}

// checkGroupKeyCommitment compares a put's commitment with the key opened from its audit copy.
// An absent commitment is not checked yet (clients do not send one so far).
func checkGroupKeyCommitment(groupKey, commitment []byte) error {
	if len(commitment) == 0 {
		return nil
	}
	if !hmac.Equal(groupKeyCommitment(groupKey), commitment) {
		return errs.ErrArgs.WrapMsg("group key commitment does not match the audit copy")
	}
	return nil
}

func (o *chatSvr) E2EEAuditCreate(ctx context.Context, req *chatpb.E2EEAuditCreateReq) (*chatpb.E2EEAuditCreateResp, error) {
	adminID, err := mctx.CheckAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	request := chatdb.E2EEAuditRequest{
		ID: hex.EncodeToString(id), ConversationID: req.ConversationID, From: time.UnixMilli(req.From).UTC(), To: time.UnixMilli(req.To).UTC(),
		Reason: req.Reason, RequestedBy: adminID, Status: chatdb.E2EEAuditPending, Uses: []chatdb.E2EEAuditUse{}, CreatedAt: time.Now().UTC(),
	}
	if err := o.groupKeys.CreateAuditRequest(ctx, request); err != nil {
		return nil, err
	}
	log.ZInfo(ctx, "E2EE audit requested", "requestID", request.ID, "by", adminID, "conversationID", req.ConversationID, "from", req.From, "to", req.To)
	return &chatpb.E2EEAuditCreateResp{RequestID: request.ID}, nil
}

// E2EEAuditReview approves or rejects a pending request. The reviewer must be another admin.
func (o *chatSvr) E2EEAuditReview(ctx context.Context, req *chatpb.E2EEAuditReviewReq) (*chatpb.E2EEAuditReviewResp, error) {
	adminID, err := mctx.CheckAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	status := chatdb.E2EEAuditRejected
	if req.Approve {
		status = chatdb.E2EEAuditApproved
	}
	reviewed, err := o.groupKeys.ReviewAuditRequest(ctx, req.RequestID, adminID, status, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if !reviewed {
		return nil, errs.ErrNoPermission.WrapMsg("not a pending request from another admin")
	}
	log.ZInfo(ctx, "E2EE audit reviewed", "requestID", req.RequestID, "by", adminID, "status", status)
	return &chatpb.E2EEAuditReviewResp{}, nil
}

// E2EEAuditDecrypt opens the audit copies of every group-key version in use during the approved
// period. Each use is recorded on the request; keys never reach the log.
func (o *chatSvr) E2EEAuditDecrypt(ctx context.Context, req *chatpb.E2EEAuditDecryptReq) (*chatpb.E2EEAuditDecryptResp, error) {
	adminID, err := mctx.CheckAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	request, err := o.groupKeys.AuditRequest(ctx, req.RequestID)
	if err != nil {
		return nil, err
	}
	if request == nil || request.Status != chatdb.E2EEAuditApproved {
		return nil, errs.ErrNoPermission.WrapMsg("audit request is not approved")
	}
	keys, err := o.groupKeys.GroupKeysBetween(ctx, request.ConversationID, request.From, request.To)
	if err != nil {
		return nil, err
	}
	resp := &chatpb.E2EEAuditDecryptResp{ConversationID: request.ConversationID, From: request.From.UnixMilli(), To: request.To.UnixMilli()}
	versions := make([]int64, 0, len(keys))
	for _, key := range keys {
		groupKey, err := o.audit.open(key)
		if err != nil {
			log.ZWarn(ctx, "E2EE audit copy did not open", nil, "requestID", req.RequestID, "version", key.Version)
			continue
		}
		versions = append(versions, key.Version)
		resp.Keys = append(resp.Keys, &chatpb.E2EEAuditKey{Version: key.Version, GroupKey: groupKey, CreatedAt: key.CreatedAt.UnixMilli()})
	}
	if err := o.groupKeys.RecordAuditUse(ctx, req.RequestID, chatdb.E2EEAuditUse{By: adminID, At: time.Now().UTC(), Versions: versions}); err != nil {
		return nil, err
	}
	log.ZInfo(ctx, "E2EE audit keys released", "requestID", req.RequestID, "by", adminID, "conversationID", request.ConversationID, "versions", len(versions))
	return resp, nil
}
