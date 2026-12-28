package chat

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/common/db/database"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	imconstant "github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/protocol/sdkws"
	"github.com/openimsdk/tools/errs"
)

// memGroupKeys is an in-memory E2EEGroupKeyStore with the same rules as the Mongo one.
type memGroupKeys struct {
	mu       sync.Mutex
	accounts map[string]chatdb.E2EEAccountKey
	keys     []chatdb.E2EEGroupKey
	wraps    map[[3]string]chatdb.E2EEGroupKeyWrap
	audits   map[string]*chatdb.E2EEAuditRequest
}

func newMemGroupKeys() *memGroupKeys {
	return &memGroupKeys{accounts: map[string]chatdb.E2EEAccountKey{}, wraps: map[[3]string]chatdb.E2EEGroupKeyWrap{}, audits: map[string]*chatdb.E2EEAuditRequest{}}
}

func wrapKey(conv string, version int64, user string) [3]string {
	return [3]string{conv, strconv.FormatInt(version, 10), user}
}

func (m *memGroupKeys) AccountKey(_ context.Context, user string) (*chatdb.E2EEAccountKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a, ok := m.accounts[user]; ok {
		return &a, nil
	}
	return nil, nil
}
func (m *memGroupKeys) AccountKeys(_ context.Context, users []string) ([]chatdb.E2EEAccountKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []chatdb.E2EEAccountKey{}
	for _, u := range users {
		if a, ok := m.accounts[u]; ok {
			a.Sealed = nil
			out = append(out, a)
		}
	}
	return out, nil
}
func (m *memGroupKeys) CreateAccountKey(_ context.Context, key chatdb.E2EEAccountKey) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.accounts[key.UserID]; ok {
		return false, nil
	}
	m.accounts[key.UserID] = key
	return true, nil
}
func (m *memGroupKeys) UpdateAccountKey(_ context.Context, user string, expected int64, aek *chatdb.E2EEAccountAEK, sealed []byte, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[user]
	if !ok || a.Current().Version != expected {
		return false, nil
	}
	a.Sealed, a.UpdatedAt = sealed, now
	if aek != nil {
		a.AEKs = append(append([]chatdb.E2EEAccountAEK{}, a.AEKs...), *aek)
	}
	m.accounts[user] = a
	return true, nil
}
func (m *memGroupKeys) ResetAccountKey(_ context.Context, user string, expectedSSK []byte, expectedVersion int64, ssk []byte, aek chatdb.E2EEAccountAEK, sealed []byte, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[user]
	if !ok || !bytes.Equal(a.SSKPublic, expectedSSK) || a.Current().Version != expectedVersion {
		return false, nil
	}
	a.SSKPublic, a.AEKs, a.Sealed, a.UpdatedAt = ssk, []chatdb.E2EEAccountAEK{aek}, sealed, now
	m.accounts[user] = a
	return true, nil
}
func (m *memGroupKeys) LatestGroupKey(_ context.Context, conv string) (*chatdb.E2EEGroupKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var latest *chatdb.E2EEGroupKey
	for i := range m.keys {
		if k := m.keys[i]; k.ConversationID == conv && (latest == nil || k.Version > latest.Version) {
			latest = &k
		}
	}
	return latest, nil
}
func (m *memGroupKeys) GroupKeys(_ context.Context, conv string, versions []int64) ([]chatdb.E2EEGroupKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []chatdb.E2EEGroupKey{}
	for _, k := range m.keys {
		for _, v := range versions {
			if k.ConversationID == conv && k.Version == v {
				out = append(out, k)
			}
		}
	}
	return out, nil
}
func (m *memGroupKeys) GroupKeysBetween(_ context.Context, conv string, from, to time.Time) ([]chatdb.E2EEGroupKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := []chatdb.E2EEGroupKey{}
	for _, k := range m.keys {
		if k.ConversationID == conv && !k.CreatedAt.After(to) {
			all = append(all, k)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Version < all[j].Version })
	out := []chatdb.E2EEGroupKey{}
	for i, k := range all {
		if i+1 < len(all) && all[i+1].CreatedAt.Before(from) {
			continue
		}
		out = append(out, k)
	}
	return out, nil
}
func (m *memGroupKeys) InsertGroupKey(_ context.Context, key chatdb.E2EEGroupKey) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range m.keys {
		if k.ConversationID == key.ConversationID && k.Version == key.Version {
			return false, nil
		}
	}
	m.keys = append(m.keys, key)
	return true, nil
}
func (m *memGroupKeys) AddGroupKeyMembers(_ context.Context, conv string, version int64, members []chatdb.E2EEGroupKeyMember) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.keys {
		if m.keys[i].ConversationID != conv || m.keys[i].Version != version {
			continue
		}
		for _, member := range members {
			if !slices.ContainsFunc(m.keys[i].Members, func(k chatdb.E2EEGroupKeyMember) bool { return k.UserID == member.UserID }) {
				m.keys[i].Members = append(m.keys[i].Members, member)
			}
		}
	}
	return nil
}
func (m *memGroupKeys) PutWraps(_ context.Context, wraps []chatdb.E2EEGroupKeyWrap) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range wraps {
		k := wrapKey(w.ConversationID, w.Version, w.UserID)
		if old, ok := m.wraps[k]; !ok || old.AEKVersion < w.AEKVersion {
			m.wraps[k] = w
		}
	}
	return nil
}
func (m *memGroupKeys) Wraps(_ context.Context, conv string, version int64) ([]chatdb.E2EEGroupKeyWrap, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []chatdb.E2EEGroupKeyWrap{}
	for _, w := range m.wraps {
		if w.ConversationID == conv && w.Version == version {
			out = append(out, w)
		}
	}
	return out, nil
}
func (m *memGroupKeys) sortedWraps(filter func(chatdb.E2EEGroupKeyWrap) bool) []chatdb.E2EEGroupKeyWrap {
	out := []chatdb.E2EEGroupKeyWrap{}
	for _, w := range m.wraps {
		if filter(w) {
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ConversationID != out[j].ConversationID {
			return out[i].ConversationID < out[j].ConversationID
		}
		return out[i].Version < out[j].Version
	})
	return out
}
func (m *memGroupKeys) UserWraps(_ context.Context, user, conv string) ([]chatdb.E2EEGroupKeyWrap, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sortedWraps(func(w chatdb.E2EEGroupKeyWrap) bool { return w.UserID == user && w.ConversationID == conv }), nil
}
func (m *memGroupKeys) UserWrapPage(_ context.Context, user, after string, conversations int) (chatdb.E2EEGroupKeyPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := m.sortedWraps(func(w chatdb.E2EEGroupKeyWrap) bool { return w.UserID == user && w.ConversationID > after })
	page := chatdb.E2EEGroupKeyPage{Wraps: []chatdb.E2EEGroupKeyWrap{}}
	seen := []string{}
	for _, w := range all {
		if len(seen) == 0 || seen[len(seen)-1] != w.ConversationID {
			if len(seen) == conversations {
				page.Next = seen[len(seen)-1]
				break
			}
			seen = append(seen, w.ConversationID)
		}
		page.Wraps = append(page.Wraps, w)
	}
	return page, nil
}
func (m *memGroupKeys) CreateAuditRequest(_ context.Context, r chatdb.E2EEAuditRequest) error {
	m.audits[r.ID] = &r
	return nil
}
func (m *memGroupKeys) AuditRequest(_ context.Context, id string) (*chatdb.E2EEAuditRequest, error) {
	if r, ok := m.audits[id]; ok {
		copy := *r
		return &copy, nil
	}
	return nil, nil
}
func (m *memGroupKeys) ReviewAuditRequest(_ context.Context, id, reviewer, status string, now time.Time) (bool, error) {
	r, ok := m.audits[id]
	if !ok || r.Status != chatdb.E2EEAuditPending || r.RequestedBy == reviewer {
		return false, nil
	}
	r.Status, r.ReviewedBy, r.ReviewedAt = status, reviewer, now
	return true, nil
}
func (m *memGroupKeys) RecordAuditUse(_ context.Context, id string, use chatdb.E2EEAuditUse) error {
	m.audits[id].Uses = append(m.audits[id].Uses, use)
	return nil
}

type groupKeyDevices struct {
	database.E2EEDatabaseInterface
	revoked  map[string]bool
	accounts map[string][]byte
}

func (d *groupKeyDevices) CreateAccount(_ context.Context, account chatdb.E2EEAccount) (bool, error) {
	if _, ok := d.accounts[account.UserID]; ok {
		return false, nil
	}
	d.accounts[account.UserID] = account.SSKPublicKey
	return true, nil
}

func (d *groupKeyDevices) FindPublicAccounts(_ context.Context, users []string) ([]chatdb.E2EEAccount, error) {
	var out []chatdb.E2EEAccount
	for _, user := range users {
		if ssk, ok := d.accounts[user]; ok {
			out = append(out, chatdb.E2EEAccount{UserID: user, SSKPublicKey: ssk})
		}
	}
	return out, nil
}

type groupKeyCache struct{ cache.E2EECache }

func (groupKeyCache) InvalidateDirectory(context.Context, string) error { return nil }

func (d *groupKeyDevices) TouchActiveDevice(_ context.Context, user, device string) error {
	if device != "d-"+user || d.revoked[user] {
		return eerrs.ErrDeviceRevoked
	}
	return nil
}

type groupKeyIM struct{ e2eeTestIM }

func (groupKeyIM) FindGroupInfo(context.Context, []string) ([]*sdkws.GroupInfo, error) {
	return []*sdkws.GroupInfo{{GroupID: "team"}}, nil
}

// groupKeyWorld is a chat server with an OpenIM stand-in whose group "team" has `members`.
type groupKeyWorld struct {
	t       *testing.T
	srv     *chatSvr
	store   *memGroupKeys
	devices *groupKeyDevices
	mu      sync.Mutex
	members []string
	notices []e2eeNotice
	// noJoined hides the group from joined-group lists, which keeps first-enrolment notices out.
	noJoined bool
	ssk      map[string]ed25519.PrivateKey
	aek      map[string][]*ecdh.PrivateKey
	audit    *ecdh.PrivateKey
}

func newGroupKeyWorld(t *testing.T, members ...string) *groupKeyWorld {
	w := &groupKeyWorld{t: t, store: newMemGroupKeys(), devices: &groupKeyDevices{revoked: map[string]bool{}, accounts: map[string][]byte{}}, members: members,
		ssk: map[string]ed25519.PrivateKey{}, aek: map[string][]*ecdh.PrivateKey{}}
	upstream := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()
		switch r.URL.Path {
		case "/group/get_group_member_list":
			// Pages as OpenIM does: pageNumber from 1, showNumber members each.
			var req struct {
				Pagination struct {
					PageNumber int `json:"pageNumber"`
					ShowNumber int `json:"showNumber"`
				} `json:"pagination"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			start := (req.Pagination.PageNumber - 1) * req.Pagination.ShowNumber
			list := []map[string]any{}
			for i := start; i >= 0 && i < len(w.members) && i < start+req.Pagination.ShowNumber; i++ {
				list = append(list, map[string]any{"userID": w.members[i], "groupID": "team"})
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"errCode": 0, "data": map[string]any{"members": list, "total": len(w.members)}})
		case "/group/get_joined_group_list":
			groups := []map[string]any{{"groupID": "team"}}
			if w.noJoined {
				groups = nil
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"errCode": 0, "data": map[string]any{"groups": groups, "total": len(groups)}})
		case "/msg/send_business_notification":
			var notice e2eeNotice
			_ = json.NewDecoder(r.Body).Decode(&notice)
			w.notices = append(w.notices, notice)
			_, _ = rw.Write([]byte(`{"errCode":0,"data":{}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	t.Cleanup(upstream.Close)
	var err error
	w.audit, err = ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ring, err := newE2EEAuditKeyring(config.E2EEAudit{CurrentVersion: 1, Keys: []config.E2EEAuditKey{{Version: 1, PrivateKey: base64.StdEncoding.EncodeToString(w.audit.Bytes())}}})
	if err != nil {
		t.Fatal(err)
	}
	w.srv = &chatSvr{e2ee: w.devices, e2eeCache: groupKeyCache{}, groupKeys: w.store, audit: ring, e2eeIM: e2eeOpenIM{api: groupKeyIM{}, url: upstream.URL, admin: "admin"}}
	return w
}

func userContext(user string) context.Context {
	return context.WithValue(context.WithValue(context.Background(), constant.RpcOpUserID, user), constant.RpcOpUserType, []string{"1"})
}

func adminContext(admin string) context.Context {
	return context.WithValue(context.WithValue(context.Background(), constant.RpcOpUserID, admin), constant.RpcOpUserType, []string{"2"})
}

func (w *groupKeyWorld) setMembers(members ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.members = members
}

func (w *groupKeyWorld) aekRequest(user string, version int64) *chatpb.E2EEKeyAccountSetReq {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		w.t.Fatal(err)
	}
	if w.ssk[user] == nil {
		_, w.ssk[user], _ = ed25519.GenerateKey(rand.Reader)
	}
	public := key.PublicKey().Bytes()
	w.aek[user] = append(w.aek[user], key)
	return &chatpb.E2EEKeyAccountSetReq{DeviceID: "d-" + user, SskPublic: w.ssk[user].Public().(ed25519.PublicKey),
		Aek: &chatpb.E2EEAEK{Version: version, Public: public, Signature: ed25519.Sign(w.ssk[user], e2eeAEKStatement(user, version, public))}, Sealed: bytes.Repeat([]byte{byte(version)}, 64)}
}

func (w *groupKeyWorld) enroll(user string) {
	if _, err := w.srv.E2EEKeyAccountSet(userContext(user), w.aekRequest(user, 1)); err != nil {
		w.t.Fatalf("enroll %s: %v", user, err)
	}
}

func (w *groupKeyWorld) seal(recipient []byte, conv string, version int64, who string, whoVersion int64, groupKey []byte) []byte {
	info, err := e2eeWrapInfo(conv, version, who, whoVersion)
	if err != nil {
		w.t.Fatal(err)
	}
	sealed, err := sealE2EE(recipient, info, groupKey)
	if err != nil {
		w.t.Fatal(err)
	}
	return sealed
}

// put seals groupKey for `users` at their current AEK and stores it as `version`.
func (w *groupKeyWorld) put(actor string, version int64, reason string, groupKey []byte, users ...string) error {
	req := &chatpb.E2EEKeyGroupPutReq{DeviceID: "d-" + actor, ConversationID: "sg_team", Version: version, Reason: reason, AuditKeyVersion: 1,
		AuditWrap: w.seal(w.audit.PublicKey().Bytes(), "sg_team", version, "audit", 1, groupKey), KeyCommitment: groupKeyCommitment(groupKey)}
	for _, u := range users {
		keys := w.aek[u]
		aekVersion := int64(len(keys))
		req.Copies = append(req.Copies, &chatpb.E2EEGroupKeyCopy{ConversationID: "sg_team", UserID: u, Version: version, AekVersion: aekVersion,
			Wrap: w.seal(keys[len(keys)-1].PublicKey().Bytes(), "sg_team", version, u, aekVersion, groupKey)})
	}
	_, err := w.srv.E2EEKeyGroupPut(userContext(actor), req)
	return err
}

func (w *groupKeyWorld) state(actor string) *chatpb.E2EEKeyGroupStateResp {
	resp, err := w.srv.E2EEKeyGroupState(userContext(actor), &chatpb.E2EEKeyGroupStateReq{DeviceID: "d-" + actor, ConversationID: "sg_team"})
	if err != nil {
		w.t.Fatalf("state for %s: %v", actor, err)
	}
	sort.Strings(resp.Missing)
	sort.Strings(resp.WithoutKey)
	return resp
}

// open lists the actor's copies and opens each with its own AEKs.
func (w *groupKeyWorld) open(actor string) map[int64][]byte {
	resp, err := w.srv.E2EEKeyGroupList(userContext(actor), &chatpb.E2EEKeyGroupListReq{DeviceID: "d-" + actor, ConversationID: "sg_team"})
	if err != nil {
		w.t.Fatalf("list for %s: %v", actor, err)
	}
	out := map[int64][]byte{}
	for _, c := range resp.Copies {
		info, _ := e2eeWrapInfo(c.ConversationID, c.Version, actor, c.AekVersion)
		key, err := openE2EE(w.aek[actor][c.AekVersion-1], info, c.Wrap)
		if err != nil {
			w.t.Fatalf("%s cannot open version %d: %v", actor, c.Version, err)
		}
		out[c.Version] = key
	}
	return out
}

func randomKey(t *testing.T) []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestAccountKeyCreateResealAndRotate(t *testing.T) {
	w := newGroupKeyWorld(t, "alice")
	ctx := userContext("alice")
	forged := w.aekRequest("alice", 1)
	forged.Aek.Signature[0] ^= 1
	if _, err := w.srv.E2EEKeyAccountSet(ctx, forged); !errors.Is(err, errs.ErrArgs) {
		t.Fatalf("forged signature: %v", err)
	}
	w.aek["alice"] = nil
	if _, err := w.srv.E2EEKeyAccountSet(ctx, w.aekRequest("alice", 2)); !errors.Is(err, eerrs.ErrKeyVersionStale) {
		t.Fatalf("first key at version 2: %v", err)
	}
	w.aek["alice"] = nil
	first := w.aekRequest("alice", 1)
	if _, err := w.srv.E2EEKeyAccountSet(ctx, first); err != nil {
		t.Fatal(err)
	}
	// A new recovery code re-seals the same key.
	first.Sealed = bytes.Repeat([]byte{9}, 80)
	if _, err := w.srv.E2EEKeyAccountSet(ctx, first); err != nil {
		t.Fatal(err)
	}
	if got, _ := w.srv.E2EEKeyAccountGet(ctx, &chatpb.E2EEKeyAccountGetReq{}); !got.Exists || !bytes.Equal(got.Sealed, first.Sealed) || len(got.Aeks) != 1 {
		t.Fatalf("after reseal: %+v", got)
	}
	if _, err := w.srv.E2EEKeyAccountSet(ctx, w.aekRequest("alice", 3)); !errors.Is(err, eerrs.ErrKeyVersionStale) {
		t.Fatalf("skipped a version: %v", err)
	}
	w.aek["alice"] = w.aek["alice"][:1]
	if _, err := w.srv.E2EEKeyAccountSet(ctx, w.aekRequest("alice", 2)); err != nil {
		t.Fatal(err)
	}
	got, _ := w.srv.E2EEKeyAccountGet(ctx, &chatpb.E2EEKeyAccountGetReq{})
	if len(got.Aeks) != 2 || got.Aeks[1].Version != 2 {
		t.Fatalf("after rotation: %+v", got.Aeks)
	}
	// Another signing key cannot take over the account, and a revoked device cannot rotate.
	other := w.aekRequest("alice", 3)
	_, w.ssk["alice"], _ = ed25519.GenerateKey(rand.Reader)
	stolen := w.aekRequest("alice", 3)
	if _, err := w.srv.E2EEKeyAccountSet(ctx, stolen); !errors.Is(err, errs.ErrNoPermission) {
		t.Fatalf("other signing key: %v", err)
	}
	w.devices.revoked["alice"] = true
	if _, err := w.srv.E2EEKeyAccountSet(ctx, other); !errors.Is(err, eerrs.ErrDeviceRevoked) {
		t.Fatalf("revoked device: %v", err)
	}
	public, err := w.srv.E2EEKeyAccountPublic(ctx, &chatpb.E2EEKeyAccountPublicReq{UserIDs: []string{"alice", "nobody"}})
	if err != nil || len(public.Accounts) != 1 || public.Accounts[0].Aek.Version != 2 || public.Accounts[0].OldestVersion != 1 {
		t.Fatalf("public keys: %+v %v", public, err)
	}
}

func TestGroupKeyVersionsFollowMembership(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob", "carol")
	w.enroll("alice")
	w.enroll("bob")

	state := w.state("alice")
	if state.Version != 0 || state.Rekey || len(state.Members) != 2 || len(state.WithoutKey) != 1 || state.WithoutKey[0] != "carol" || state.AuditKeyVersion != 1 {
		t.Fatalf("initial state: %+v", state)
	}
	v1 := randomKey(t)
	if err := w.put("alice", 1, "create", v1, "alice"); !errors.Is(err, eerrs.ErrGroupKeyMembers) {
		t.Fatalf("copy for bob missing: %v", err)
	}
	if err := w.put("alice", 2, "remove", v1, "alice", "bob"); !errors.Is(err, eerrs.ErrGroupKeyConflict) {
		t.Fatalf("first version must be 1: %v", err)
	}
	if err := w.put("alice", 1, "create", v1, "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	if err := w.put("bob", 1, "create", randomKey(t), "alice", "bob"); !errors.Is(err, eerrs.ErrGroupKeyConflict) {
		t.Fatalf("second creator: %v", err)
	}
	if got := w.open("bob"); !bytes.Equal(got[1], v1) {
		t.Fatal("bob cannot read version 1")
	}

	// Carol turns encryption on: she shows up as missing, and any member gives her the copies.
	w.enroll("carol")
	if state := w.state("bob"); len(state.Missing) != 1 || state.Missing[0] != "carol" || state.Rekey {
		t.Fatalf("after carol enrolls: %+v", state)
	}
	carolPublic := w.aek["carol"][0].PublicKey().Bytes()
	add := &chatpb.E2EEKeyGroupAddReq{DeviceID: "d-bob", ConversationID: "sg_team", Copies: []*chatpb.E2EEGroupKeyCopy{
		{ConversationID: "sg_team", UserID: "carol", Version: 1, AekVersion: 1, Wrap: w.seal(carolPublic, "sg_team", 1, "carol", 1, v1)}}}
	if _, err := w.srv.E2EEKeyGroupAdd(userContext("bob"), add); err != nil {
		t.Fatal(err)
	}
	if got := w.open("carol"); !bytes.Equal(got[1], v1) {
		t.Fatal("carol cannot read history")
	}
	if state := w.state("alice"); len(state.Missing) != 0 || state.Rekey {
		t.Fatalf("after adding carol: %+v", state)
	}

	// Bob is removed: the key must change, without bob, and bob never sees the new version.
	w.setMembers("alice", "carol")
	if state := w.state("alice"); !state.Rekey {
		t.Fatal("no rekey after a removal")
	}
	if _, err := w.srv.E2EEKeyGroupAdd(userContext("bob"), add); !errors.Is(err, errE2EENotMember) {
		t.Fatalf("removed member added copies: %v", err)
	}
	v2 := randomKey(t)
	if err := w.put("carol", 2, "remove", v2, "alice", "bob", "carol"); !errors.Is(err, eerrs.ErrGroupKeyMembers) {
		t.Fatalf("copy for a removed member: %v", err)
	}
	if err := w.put("carol", 2, "remove", v2, "alice", "carol"); err != nil {
		t.Fatal(err)
	}
	if err := w.put("alice", 2, "remove", randomKey(t), "alice", "carol"); !errors.Is(err, eerrs.ErrGroupKeyConflict) {
		t.Fatalf("second rekey: %v", err)
	}
	if state := w.state("alice"); state.Rekey || state.Version != 2 {
		t.Fatalf("after rekey: %+v", state)
	}
	if got := w.open("bob"); len(got) != 1 {
		t.Fatalf("bob holds versions %v", got)
	}
	if got := w.open("alice"); !bytes.Equal(got[1], v1) || !bytes.Equal(got[2], v2) {
		t.Fatal("alice cannot read both versions")
	}

	// Carol rotates her AEK after revoking a device: the group must change keys again.
	w.aek["carol"] = w.aek["carol"][:1]
	if _, err := w.srv.E2EEKeyAccountSet(userContext("carol"), w.aekRequest("carol", 2)); err != nil {
		t.Fatal(err)
	}
	if state := w.state("alice"); !state.Rekey {
		t.Fatal("no rekey after an AEK rotation")
	}
	if err := w.put("alice", 3, "revoke", randomKey(t), "alice", "carol"); err != nil {
		t.Fatal(err)
	}
	if got := w.open("carol"); len(got) != 3 {
		t.Fatalf("carol holds versions %v", got)
	}

	// Every account that got a copy hears about it (sent off the request path).
	deadline := time.Now().Add(3 * time.Second)
	for {
		w.mu.Lock()
		got := map[string]bool{}
		for _, n := range w.notices {
			if n.Key == "xim.e2ee.groupkey" && n.ReliabilityLevel == imconstant.ReliableNotificationNoMsg {
				got[n.RecvUserID] = true
			}
		}
		w.mu.Unlock()
		if got["alice"] && got["bob"] && got["carol"] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("group key notices reached %v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A member who got a version after it was made (a later member, given the history) holds it as
// much as those it was made for: their leaving, or rotating their AEK, needs a new version too.
func TestGroupKeyLaterMemberLeavingOrRotatingNeedsANewVersion(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob", "carol")
	w.enroll("alice")
	w.enroll("bob")
	v1 := randomKey(t)
	if err := w.put("alice", 1, "create", v1, "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	w.enroll("carol")
	share := func(actor string, aekVersion int64) {
		t.Helper()
		public := w.aek["carol"][aekVersion-1].PublicKey().Bytes()
		add := &chatpb.E2EEKeyGroupAddReq{DeviceID: "d-" + actor, ConversationID: "sg_team", Copies: []*chatpb.E2EEGroupKeyCopy{
			{ConversationID: "sg_team", UserID: "carol", Version: 1, AekVersion: aekVersion, Wrap: w.seal(public, "sg_team", 1, "carol", aekVersion, v1)}}}
		if _, err := w.srv.E2EEKeyGroupAdd(userContext(actor), add); err != nil {
			t.Fatal(err)
		}
	}
	share("bob", 1)
	// A second copy (another member did the same) keeps one entry, at the first AEK version.
	share("alice", 1)
	if state := w.state("alice"); state.Rekey || len(state.Missing) != 0 {
		t.Fatalf("after giving carol the history: %+v", state)
	}

	// Carol rotates her AEK (she revoked a device) and seals the version to her new key herself:
	// the revoked device still holds the old AEK, so the key must change.
	if _, err := w.srv.E2EEKeyAccountSet(userContext("carol"), w.aekRequest("carol", 2)); err != nil {
		t.Fatal(err)
	}
	share("carol", 2)
	if state := w.state("alice"); !state.Rekey {
		t.Fatal("no rekey after a later member rotated their AEK")
	}
	v2 := randomKey(t)
	if err := w.put("alice", 2, "revoke", v2, "alice", "bob", "carol"); err != nil {
		t.Fatal(err)
	}
	if state := w.state("alice"); state.Rekey {
		t.Fatalf("after version 2: %+v", state)
	}

	// The same with leaving: a member given version 2 afterwards, then removed.
	w.setMembers("alice", "bob", "carol")
	w.setMembers("alice", "bob")
	if state := w.state("alice"); !state.Rekey {
		t.Fatal("no rekey after carol (made for version 2) left")
	}
	v3 := randomKey(t)
	if err := w.put("alice", 3, "remove", v3, "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	w.setMembers("alice", "bob", "carol")
	public := w.aek["carol"][1].PublicKey().Bytes()
	add := &chatpb.E2EEKeyGroupAddReq{DeviceID: "d-bob", ConversationID: "sg_team", Copies: []*chatpb.E2EEGroupKeyCopy{
		{ConversationID: "sg_team", UserID: "carol", Version: 3, AekVersion: 2, Wrap: w.seal(public, "sg_team", 3, "carol", 2, v3)}}}
	if _, err := w.srv.E2EEKeyGroupAdd(userContext("bob"), add); err != nil {
		t.Fatal(err)
	}
	if state := w.state("alice"); state.Rekey {
		t.Fatalf("carol back, holding version 3: %+v", state)
	}
	w.setMembers("alice", "bob")
	if state := w.state("alice"); !state.Rekey {
		t.Fatal("no rekey after a member who joined later (given version 3) left")
	}
}

func TestGroupKeyPutRetryAfterPartialStore(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob")
	w.enroll("alice")
	w.enroll("bob")
	key := randomKey(t)
	req := &chatpb.E2EEKeyGroupPutReq{DeviceID: "d-alice", ConversationID: "sg_team", Version: 1, Reason: "create", AuditKeyVersion: 1,
		AuditWrap: w.seal(w.audit.PublicKey().Bytes(), "sg_team", 1, "audit", 1, key), KeyCommitment: groupKeyCommitment(key)}
	for _, u := range []string{"alice", "bob"} {
		req.Copies = append(req.Copies, &chatpb.E2EEGroupKeyCopy{ConversationID: "sg_team", UserID: u, Version: 1, AekVersion: 1, Wrap: w.seal(w.aek[u][0].PublicKey().Bytes(), "sg_team", 1, u, 1, key)})
	}
	if _, err := w.srv.E2EEKeyGroupPut(userContext("alice"), req); err != nil {
		t.Fatal(err)
	}
	w.store.wraps = map[[3]string]chatdb.E2EEGroupKeyWrap{} // the copies were lost
	if _, err := w.srv.E2EEKeyGroupPut(userContext("alice"), req); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got := w.open("bob"); !bytes.Equal(got[1], key) {
		t.Fatal("retry did not restore bob's copy")
	}
	w.audit = nil
	w.srv.audit = &e2eeAuditKeyring{}
	if _, err := w.srv.E2EEKeyGroupPut(userContext("alice"), req); !errors.Is(err, eerrs.ErrFeatureDisabled) {
		t.Fatalf("without an audit key: %v", err)
	}
}

func TestGroupKeyListPagesByConversation(t *testing.T) {
	w := newGroupKeyWorld(t, "alice")
	w.enroll("alice")
	for _, conv := range []string{"sg_a", "sg_b", "sg_c"} {
		for v := int64(1); v <= 2; v++ {
			_ = w.store.PutWraps(context.Background(), []chatdb.E2EEGroupKeyWrap{{ConversationID: conv, Version: v, UserID: "alice", AEKVersion: 1, Wrap: make([]byte, 80)}})
		}
	}
	ctx := userContext("alice")
	first, err := w.srv.E2EEKeyGroupList(ctx, &chatpb.E2EEKeyGroupListReq{DeviceID: "d-alice", Limit: 2})
	if err != nil || len(first.Copies) != 4 || first.Next != "sg_b" {
		t.Fatalf("first page: %d copies, next %q, %v", len(first.Copies), first.Next, err)
	}
	second, err := w.srv.E2EEKeyGroupList(ctx, &chatpb.E2EEKeyGroupListReq{DeviceID: "d-alice", Limit: 2, After: first.Next})
	if err != nil || len(second.Copies) != 2 || second.Next != "" || second.Copies[0].ConversationID != "sg_c" {
		t.Fatalf("second page: %+v %v", second, err)
	}
	if _, err := w.srv.E2EEKeyGroupList(userContext("alice"), &chatpb.E2EEKeyGroupListReq{DeviceID: "d-other"}); err == nil {
		t.Fatal("listed from an unregistered device")
	}
}

func TestAuditNeedsAnotherAdminAndReleasesOnlyThePeriod(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob")
	w.enroll("alice")
	w.enroll("bob")
	v1, v2, v3 := randomKey(t), randomKey(t), randomKey(t)
	if err := w.put("alice", 1, "create", v1, "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC()
	w.store.keys[0].CreatedAt = base.Add(-3 * time.Hour)
	w.setMembers("alice")
	if err := w.put("alice", 2, "remove", v2, "alice"); err != nil {
		t.Fatal(err)
	}
	w.store.keys[1].CreatedAt = base.Add(-2 * time.Hour)
	w.setMembers("alice", "bob")
	w.aek["alice"] = w.aek["alice"][:1]
	if _, err := w.srv.E2EEKeyAccountSet(userContext("alice"), w.aekRequest("alice", 2)); err != nil {
		t.Fatal(err)
	}
	if err := w.put("alice", 3, "revoke", v3, "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	w.store.keys[2].CreatedAt = base.Add(-1 * time.Hour)

	create := &chatpb.E2EEAuditCreateReq{ConversationID: "sg_team", From: base.Add(-150 * time.Minute).UnixMilli(), To: base.Add(-90 * time.Minute).UnixMilli(), Reason: "complaint 42"}
	if _, err := w.srv.E2EEAuditCreate(userContext("alice"), create); !errors.Is(err, errs.ErrNoPermission) {
		t.Fatalf("a user created an audit: %v", err)
	}
	created, err := w.srv.E2EEAuditCreate(adminContext("admin-a"), create)
	if err != nil {
		t.Fatal(err)
	}
	decrypt := &chatpb.E2EEAuditDecryptReq{RequestID: created.RequestID}
	if _, err := w.srv.E2EEAuditDecrypt(adminContext("admin-a"), decrypt); !errors.Is(err, errs.ErrNoPermission) {
		t.Fatalf("released before approval: %v", err)
	}
	if _, err := w.srv.E2EEAuditReview(adminContext("admin-a"), &chatpb.E2EEAuditReviewReq{RequestID: created.RequestID, Approve: true}); !errors.Is(err, errs.ErrNoPermission) {
		t.Fatalf("self approval: %v", err)
	}
	if _, err := w.srv.E2EEAuditReview(adminContext("admin-b"), &chatpb.E2EEAuditReviewReq{RequestID: created.RequestID, Approve: true}); err != nil {
		t.Fatal(err)
	}
	released, err := w.srv.E2EEAuditDecrypt(adminContext("admin-a"), decrypt)
	if err != nil {
		t.Fatal(err)
	}
	// The period starts while version 1 is in use and ends while version 2 is: version 3 stays closed.
	if len(released.Keys) != 2 || !bytes.Equal(released.Keys[0].GroupKey, v1) || !bytes.Equal(released.Keys[1].GroupKey, v2) {
		t.Fatalf("released %d keys", len(released.Keys))
	}
	if uses := w.store.audits[created.RequestID].Uses; len(uses) != 1 || uses[0].By != "admin-a" || len(uses[0].Versions) != 2 {
		t.Fatalf("audit log: %+v", uses)
	}
}

func TestAccountKeyCreatesTheDeviceRegistryRecordWithTheSameSigningKey(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob")
	w.enroll("alice")
	if !bytes.Equal(w.devices.accounts["alice"], w.ssk["alice"].Public().(ed25519.PublicKey)) {
		t.Fatal("the account record must hold the account signing key")
	}
	// An account whose record already has another signing key is refused.
	w.devices.accounts["bob"] = bytes.Repeat([]byte{9}, 32)
	if _, err := w.srv.E2EEKeyAccountSet(userContext("bob"), w.aekRequest("bob", 1)); !errors.Is(err, eerrs.ErrAccountAlreadyRegister) {
		t.Fatalf("expected the existing account to be refused, got %v", err)
	}
	if key, _ := w.store.AccountKey(context.Background(), "bob"); key != nil {
		t.Fatal("a refused account must not get an account key")
	}
}

func TestGroupKeyMembersArePagedUpToTheLimit(t *testing.T) {
	members := []string{"alice"}
	for i := 1; i < 250; i++ {
		members = append(members, fmt.Sprintf("m%03d", i))
	}
	w := newGroupKeyWorld(t, members...)
	w.enroll("alice")
	// Every member beyond the first page is seen: all of them still lack an account key.
	if got := w.state("alice"); len(got.WithoutKey) != 249 || len(got.Members) != 1 {
		t.Fatalf("members = %d, without key = %d", len(got.Members), len(got.WithoutKey))
	}
	for i := 250; i <= chatpb.E2EEGroupKeyMaxMembers; i++ {
		members = append(members, fmt.Sprintf("m%03d", i))
	}
	w.setMembers(members...)
	_, err := w.srv.E2EEKeyGroupState(userContext("alice"), &chatpb.E2EEKeyGroupStateReq{DeviceID: "d-alice", ConversationID: "sg_team"})
	if !errors.Is(err, eerrs.ErrGroupTooLarge) {
		t.Fatalf("a group of %d: %v", len(members), err)
	}
}

func TestFirstAccountKeyAsksMembersToShare(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob", "erin")
	w.enroll("alice")
	w.enroll("bob")
	if err := w.put("alice", 1, "create", randomKey(t), "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	// Erin enables encryption after the group already has a key: alice and bob hear about it,
	// so whoever is online gives the new account copies without waiting for someone to send.
	w.enroll("erin")
	deadline := time.Now().Add(3 * time.Second)
	for {
		w.mu.Lock()
		got := map[string]bool{}
		for _, n := range w.notices {
			if n.Key == "xim.e2ee.roster" && strings.Contains(n.Data, "sg_team") {
				got[n.RecvUserID] = true
			}
		}
		w.mu.Unlock()
		if got["alice"] && got["bob"] && !got["erin"] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("roster notices reached %v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
