package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"time"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
)

// Group-key encryption endpoints (react-native-chat docs/openim/XIM_E2EE_GROUP_KEY_DESIGN_2026-12-02.md §4).
// Each group-key version is sealed once to every member account's current AEK and once to the
// audit key. Versions change only when someone leaves or an account rotates its AEK; adding a
// member only adds copies.

func (o *chatSvr) E2EEKeyAccountSet(ctx context.Context, req *chatpb.E2EEKeyAccountSetReq) (*chatpb.E2EEKeyAccountSetResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	if !verifyE2EEAEK(req.SskPublic, userID, req.Aek.Version, req.Aek.Public, req.Aek.Signature) {
		return nil, errs.ErrArgs.WrapMsg("account key signature does not verify")
	}
	now := time.Now().UTC()
	aek := chatdb.E2EEAccountAEK{Version: req.Aek.Version, Public: req.Aek.Public, Signature: req.Aek.Signature, CreatedAt: now}
	existing, err := o.groupKeys.AccountKey(ctx, userID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		// The first device of the account: it registers its device certificate right after.
		if aek.Version != 1 {
			return nil, eerrs.ErrKeyVersionStale
		}
		// The device registry (register, revoke, pairing, directory) still checks certificates
		// against the account record, so create it with the same signing key.
		if err := o.ensureE2EEAccountRecord(ctx, userID, req.SskPublic); err != nil {
			return nil, err
		}
		created, err := o.groupKeys.CreateAccountKey(ctx, chatdb.E2EEAccountKey{
			UserID: userID, SSKPublic: req.SskPublic, AEKs: []chatdb.E2EEAccountAEK{aek}, Sealed: req.Sealed, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return nil, err
		}
		if !created {
			return nil, eerrs.ErrKeyVersionStale
		}
		log.ZInfo(ctx, "E2EE account key created", "userID", userID)
		o.notifyFirstAccountKey(ctx, userID)
		return &chatpb.E2EEKeyAccountSetResp{}, nil
	}
	if err := o.e2ee.TouchActiveDevice(ctx, userID, req.DeviceID); err != nil {
		return nil, err
	}
	if !bytes.Equal(existing.SSKPublic, req.SskPublic) {
		return nil, errs.ErrNoPermission.WrapMsg("account signing key differs")
	}
	current := existing.Current()
	var appended *chatdb.E2EEAccountAEK
	switch aek.Version {
	case current.Version:
		// Same key, new recovery code (or a retry): replace only the sealed secrets.
		if !bytes.Equal(current.Public, aek.Public) {
			return nil, eerrs.ErrKeyVersionStale
		}
	case current.Version + 1:
		appended = &aek
	default:
		return nil, eerrs.ErrKeyVersionStale
	}
	updated, err := o.groupKeys.UpdateAccountKey(ctx, userID, current.Version, appended, req.Sealed, now)
	if err != nil {
		return nil, err
	}
	if !updated {
		return nil, eerrs.ErrKeyVersionStale
	}
	log.ZInfo(ctx, "E2EE account key updated", "userID", userID, "aekVersion", aek.Version, "rotated", appended != nil)
	return &chatpb.E2EEKeyAccountSetResp{}, nil
}

// ensureE2EEAccountRecord creates the account record the device registry reads, holding only the
// signing key. A retry finds the same key; an account that already has another signing key
// cannot start group-key encryption until it is reset.
func (o *chatSvr) ensureE2EEAccountRecord(ctx context.Context, userID string, sskPublic []byte) error {
	created, err := o.e2ee.CreateAccount(ctx, chatdb.E2EEAccount{UserID: userID, SSKPublicKey: sskPublic, AMKVersion: 1, BackupKeyVersion: 1, UpdatedAt: time.Now().UTC()})
	if err != nil {
		return err
	}
	if !created {
		accounts, err := o.e2ee.FindPublicAccounts(ctx, []string{userID})
		if err != nil {
			return err
		}
		if len(accounts) != 1 || !bytes.Equal(accounts[0].SSKPublicKey, sskPublic) {
			return eerrs.ErrAccountAlreadyRegister.WrapMsg("encryption account already exists")
		}
	}
	return o.invalidateEncryptionDirectory(ctx, userID)
}

func aekToPB(aek chatdb.E2EEAccountAEK) *chatpb.E2EEAEK {
	return &chatpb.E2EEAEK{Version: aek.Version, Public: aek.Public, Signature: aek.Signature}
}

func accountPublicToPB(account chatdb.E2EEAccountKey) *chatpb.E2EEAccountPublic {
	return &chatpb.E2EEAccountPublic{UserID: account.UserID, SskPublic: account.SSKPublic, Aek: aekToPB(account.Current()), OldestVersion: account.Oldest()}
}

func (o *chatSvr) E2EEKeyAccountGet(ctx context.Context, _ *chatpb.E2EEKeyAccountGetReq) (*chatpb.E2EEKeyAccountGetResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	account, err := o.groupKeys.AccountKey(ctx, userID)
	if err != nil || account == nil {
		return &chatpb.E2EEKeyAccountGetResp{}, err
	}
	resp := &chatpb.E2EEKeyAccountGetResp{Exists: true, SskPublic: account.SSKPublic, Sealed: account.Sealed}
	for _, aek := range account.AEKs {
		resp.Aeks = append(resp.Aeks, aekToPB(aek))
	}
	return resp, nil
}

func (o *chatSvr) E2EEKeyAccountPublic(ctx context.Context, req *chatpb.E2EEKeyAccountPublicReq) (*chatpb.E2EEKeyAccountPublicResp, error) {
	if _, _, err := mctx.Check(ctx); err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	accounts, err := o.groupKeys.AccountKeys(ctx, req.UserIDs)
	if err != nil {
		return nil, err
	}
	resp := &chatpb.E2EEKeyAccountPublicResp{}
	for _, account := range accounts {
		resp.Accounts = append(resp.Accounts, accountPublicToPB(account))
	}
	return resp, nil
}

// groupKeyView is what the server knows about a conversation's keys right now.
type groupKeyView struct {
	members  map[string]bool
	accounts map[string]chatdb.E2EEAccountKey
	latest   *chatdb.E2EEGroupKey
}

func (o *chatSvr) groupKeyView(ctx context.Context, userID, deviceID, conversationID string) (*groupKeyView, error) {
	if err := o.e2ee.TouchActiveDevice(ctx, userID, deviceID); err != nil {
		return nil, err
	}
	members, err := o.e2eeIM.members(ctx, userID, conversationID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(members))
	for id := range members {
		ids = append(ids, id)
	}
	accounts, err := o.groupKeys.AccountKeys(ctx, ids)
	if err != nil {
		return nil, err
	}
	view := &groupKeyView{members: members, accounts: make(map[string]chatdb.E2EEAccountKey, len(accounts))}
	for _, account := range accounts {
		if len(account.AEKs) > 0 {
			view.accounts[account.UserID] = account
		}
	}
	view.latest, err = o.groupKeys.LatestGroupKey(ctx, conversationID)
	return view, err
}

// rekey reports whether the latest version must be replaced: someone it was sealed to has left,
// or has since rotated their AEK (a revoked device may hold the old one).
func (v *groupKeyView) rekey() bool {
	if v.latest == nil {
		return false
	}
	for _, member := range v.latest.Members {
		if !v.members[member.UserID] {
			return true
		}
		if account, ok := v.accounts[member.UserID]; ok && account.Current().Version > member.AEKVersion {
			return true
		}
	}
	return false
}

func (o *chatSvr) E2EEKeyGroupState(ctx context.Context, req *chatpb.E2EEKeyGroupStateReq) (*chatpb.E2EEKeyGroupStateResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	view, err := o.groupKeyView(ctx, userID, req.DeviceID, req.ConversationID)
	if err != nil {
		return nil, err
	}
	resp := &chatpb.E2EEKeyGroupStateResp{Rekey: view.rekey()}
	resp.AuditKeyVersion, resp.AuditPublic = o.audit.currentPublic()
	held := map[string]int64{}
	if view.latest != nil {
		resp.Version = view.latest.Version
		wraps, err := o.groupKeys.Wraps(ctx, req.ConversationID, view.latest.Version)
		if err != nil {
			return nil, err
		}
		for _, wrap := range wraps {
			held[wrap.UserID] = wrap.AEKVersion
		}
	}
	for id := range view.members {
		account, ok := view.accounts[id]
		if !ok {
			resp.WithoutKey = append(resp.WithoutKey, id)
			continue
		}
		resp.Members = append(resp.Members, accountPublicToPB(account))
		// No usable copy of the latest version: a new member, or one who reset the account.
		if view.latest != nil && held[id] < account.Oldest() {
			resp.Missing = append(resp.Missing, id)
		}
	}
	return resp, nil
}

func (o *chatSvr) E2EEKeyGroupPut(ctx context.Context, req *chatpb.E2EEKeyGroupPutReq) (*chatpb.E2EEKeyGroupPutResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	if version, _ := o.audit.currentPublic(); version == 0 {
		return nil, eerrs.ErrFeatureDisabled
	} else if req.AuditKeyVersion != version {
		return nil, eerrs.ErrKeyVersionStale
	}
	// The audit copy must really be a group key sealed to the audit key, and the same key the
	// commitment (so the members' copies) commits to.
	groupKey, err := o.audit.openPut(req.ConversationID, req.Version, req.AuditKeyVersion, req.AuditWrap)
	if err != nil {
		return nil, err
	}
	err = checkGroupKeyCommitment(groupKey, req.KeyCommitment)
	clear(groupKey)
	if err != nil {
		return nil, err
	}
	view, err := o.groupKeyView(ctx, userID, req.DeviceID, req.ConversationID)
	if err != nil {
		return nil, err
	}
	copies := groupKeyCopies(req.Copies, userID, time.Now().UTC())
	if view.latest != nil && view.latest.Version == req.Version && view.latest.CreatedBy == userID &&
		view.latest.CreatedDevice == req.DeviceID && bytes.Equal(view.latest.AuditWrap, req.AuditWrap) {
		// A retry after the version was stored but before every copy was.
		if err := o.groupKeys.PutWraps(ctx, copies); err != nil {
			return nil, err
		}
		o.notifyGroupKey(ctx, req.ConversationID, req.Version, copies)
		return &chatpb.E2EEKeyGroupPutResp{}, nil
	}
	next := int64(1)
	if view.latest != nil {
		next = view.latest.Version + 1
	}
	if req.Version != next {
		return nil, eerrs.ErrGroupKeyConflict.WithDetail(strconv.FormatInt(next-1, 10))
	}
	if _, ok := view.accounts[userID]; !ok {
		return nil, eerrs.ErrKeyVersionStale
	}
	// One copy for every member that has an account key, each sealed to its current AEK.
	members := make([]chatdb.E2EEGroupKeyMember, 0, len(copies))
	seen := map[string]bool{}
	for _, c := range copies {
		account, ok := view.accounts[c.UserID]
		if !ok || !view.members[c.UserID] || seen[c.UserID] || c.AEKVersion != account.Current().Version {
			return nil, eerrs.ErrGroupKeyMembers
		}
		seen[c.UserID] = true
		members = append(members, chatdb.E2EEGroupKeyMember{UserID: c.UserID, AEKVersion: c.AEKVersion})
	}
	for id := range view.accounts {
		if view.members[id] && !seen[id] {
			return nil, eerrs.ErrGroupKeyMembers
		}
	}
	inserted, err := o.groupKeys.InsertGroupKey(ctx, chatdb.E2EEGroupKey{
		ConversationID: req.ConversationID, Version: req.Version, CreatedBy: userID, CreatedDevice: req.DeviceID, Reason: req.Reason,
		AuditKeyVersion: req.AuditKeyVersion, AuditWrap: req.AuditWrap, KeyCommitment: req.KeyCommitment, Members: members, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, eerrs.ErrGroupKeyConflict.WithDetail(strconv.FormatInt(req.Version, 10))
	}
	if err := o.groupKeys.PutWraps(ctx, copies); err != nil {
		return nil, err
	}
	log.ZInfo(ctx, "E2EE group key stored", "conversationID", req.ConversationID, "version", req.Version, "reason", req.Reason, "copies", len(copies))
	o.notifyGroupKey(ctx, req.ConversationID, req.Version, copies)
	return &chatpb.E2EEKeyGroupPutResp{}, nil
}

func (o *chatSvr) E2EEKeyGroupAdd(ctx context.Context, req *chatpb.E2EEKeyGroupAddReq) (*chatpb.E2EEKeyGroupAddResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	view, err := o.groupKeyView(ctx, userID, req.DeviceID, req.ConversationID)
	if err != nil {
		return nil, err
	}
	copies := groupKeyCopies(req.Copies, userID, time.Now().UTC())
	for _, c := range copies {
		account, ok := view.accounts[c.UserID]
		if !ok || !view.members[c.UserID] || c.AEKVersion != account.Current().Version || view.latest == nil || c.Version > view.latest.Version {
			return nil, eerrs.ErrGroupKeyMembers
		}
	}
	// A member who joined after a version was made holds it too: list them on it (before the copy
	// is stored), so that their leaving or rotating their AEK makes a new version (rekey), as for
	// the members it was made for.
	added := map[int64][]chatdb.E2EEGroupKeyMember{}
	for _, c := range copies {
		added[c.Version] = append(added[c.Version], chatdb.E2EEGroupKeyMember{UserID: c.UserID, AEKVersion: c.AEKVersion})
	}
	for version, members := range added {
		if err := o.groupKeys.AddGroupKeyMembers(ctx, req.ConversationID, version, members); err != nil {
			return nil, err
		}
	}
	if err := o.groupKeys.PutWraps(ctx, copies); err != nil {
		return nil, err
	}
	log.ZInfo(ctx, "E2EE group key copies added", "conversationID", req.ConversationID, "copies", len(copies))
	o.notifyGroupKey(ctx, req.ConversationID, view.latest.Version, copies)
	return &chatpb.E2EEKeyGroupAddResp{}, nil
}

func (o *chatSvr) E2EEKeyGroupList(ctx context.Context, req *chatpb.E2EEKeyGroupListReq) (*chatpb.E2EEKeyGroupListResp, error) {
	userID, _, err := mctx.Check(ctx)
	if err != nil {
		return nil, err
	}
	if err := req.Check(); err != nil {
		return nil, err
	}
	if err := o.e2ee.TouchActiveDevice(ctx, userID, req.DeviceID); err != nil {
		return nil, err
	}
	account, err := o.groupKeys.AccountKey(ctx, userID)
	if err != nil {
		return nil, err
	}
	resp := &chatpb.E2EEKeyGroupListResp{}
	if account == nil {
		return resp, nil
	}
	var wraps []chatdb.E2EEGroupKeyWrap
	if req.ConversationID != "" {
		// Only copies addressed to this account: a member who left keeps the versions sealed
		// to it while it was a member and never gets later ones.
		wraps, err = o.groupKeys.UserWraps(ctx, userID, req.ConversationID)
	} else {
		limit := int(req.Limit)
		if limit == 0 {
			limit = chatpb.E2EEGroupKeyMaxPage
		}
		var page chatdb.E2EEGroupKeyPage
		page, err = o.groupKeys.UserWrapPage(ctx, userID, req.After, limit)
		wraps, resp.Next = page.Wraps, page.Next
	}
	if err != nil {
		return nil, err
	}
	for _, wrap := range wraps {
		// Copies sealed to an AEK the account no longer holds (before a reset) cannot be opened.
		if wrap.AEKVersion < account.Oldest() {
			continue
		}
		resp.Copies = append(resp.Copies, &chatpb.E2EEGroupKeyCopy{ConversationID: wrap.ConversationID, UserID: wrap.UserID, Version: wrap.Version, AekVersion: wrap.AEKVersion, Wrap: wrap.Wrap})
	}
	if err := o.withCommitments(ctx, resp.Copies); err != nil {
		return nil, err
	}
	return resp, nil
}

func groupKeyCopies(in []*chatpb.E2EEGroupKeyCopy, sender string, now time.Time) []chatdb.E2EEGroupKeyWrap {
	out := make([]chatdb.E2EEGroupKeyWrap, 0, len(in))
	for _, c := range in {
		out = append(out, chatdb.E2EEGroupKeyWrap{ConversationID: c.ConversationID, Version: c.Version, UserID: c.UserID, AEKVersion: c.AekVersion, Wrap: c.Wrap, SentBy: sender, CreatedAt: now})
	}
	return out
}

// notifyGroupKey tells each account that got a copy to fetch it. Best effort and off the request
// path: a client that misses it fetches on demand when a message needs that version.
func (o *chatSvr) notifyGroupKey(ctx context.Context, conversationID string, version int64, copies []chatdb.E2EEGroupKeyWrap) {
	users := map[string]bool{}
	for _, c := range copies {
		users[c.UserID] = true
	}
	payload, err := json.Marshal(struct {
		ConversationID string `json:"conversationID"`
		Version        int64  `json:"version"`
	}{conversationID, version})
	if err != nil {
		return
	}
	go func() {
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		bounded = imapi.WithRedactedLogs(bounded)
		token, err := o.e2eeIM.api.ImAdminTokenWithDefaultAdmin(bounded)
		if err != nil {
			log.ZWarn(bounded, "E2EE group key notice failed", eerrs.RedactE2EEError(err))
			return
		}
		bounded = mctx.WithApiToken(bounded, token)
		for user := range users {
			if bounded.Err() != nil {
				return
			}
			_, err := imapi.NewApiCaller[e2eeNotice, struct{}]("/msg/send_business_notification").Call(bounded, o.e2eeIM.url, &e2eeNotice{
				Key: "xim.e2ee.groupkey", Data: string(payload), SendUserID: o.e2eeIM.admin, RecvUserID: user, ReliabilityLevel: constant.ReliableNotificationNoMsg,
			})
			if err != nil {
				log.ZWarn(bounded, "E2EE group key notice failed", eerrs.RedactE2EEError(err), "userID", user)
			}
		}
	}()
}

// withCommitments fills in each copy's key commitment from its version's record, so members can
// check that their copy holds the key the audit copy holds. Every stored version has one
// (E2EEKeyGroupPut requires it).
func (o *chatSvr) withCommitments(ctx context.Context, copies []*chatpb.E2EEGroupKeyCopy) error {
	versions := map[string][]int64{}
	for _, c := range copies {
		versions[c.ConversationID] = append(versions[c.ConversationID], c.Version)
	}
	commitments := map[string]map[int64][]byte{}
	for conversationID, list := range versions {
		keys, err := o.groupKeys.GroupKeys(ctx, conversationID, list)
		if err != nil {
			return err
		}
		byVersion := map[int64][]byte{}
		for _, key := range keys {
			byVersion[key.Version] = key.KeyCommitment
		}
		commitments[conversationID] = byVersion
	}
	for _, c := range copies {
		c.KeyCommitment = commitments[c.ConversationID][c.Version]
	}
	return nil
}
