package chat

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/openimsdk/tools/errs"

	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
)

// putWithAuditWrap stores version 1 for alice and bob with the given audit copy.
func putWithAuditWrap(w *groupKeyWorld, groupKey, auditWrap []byte) error {
	req := &chatpb.E2EEKeyGroupPutReq{DeviceID: "d-alice", ConversationID: "sg_team", Version: 1, Reason: "create", AuditKeyVersion: 1, AuditWrap: auditWrap,
		KeyCommitment: groupKeyCommitment(groupKey)}
	for _, u := range []string{"alice", "bob"} {
		req.Copies = append(req.Copies, &chatpb.E2EEGroupKeyCopy{ConversationID: "sg_team", UserID: u, Version: 1, AekVersion: 1,
			Wrap: w.seal(w.aek[u][0].PublicKey().Bytes(), "sg_team", 1, u, 1, groupKey)})
	}
	_, err := w.srv.E2EEKeyGroupPut(userContext("alice"), req)
	return err
}

func TestGroupKeyPutRejectsAuditCopyThatDoesNotOpen(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob")
	w.enroll("alice")
	w.enroll("bob")
	key := randomKey(t)
	other, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	filler := make([]byte, chatpb.E2EEGroupKeyCopySize)
	if _, err := rand.Read(filler); err != nil {
		t.Fatal(err)
	}
	bad := map[string][]byte{
		"random bytes of the right length": filler,
		"sealed to another key":            w.seal(other.PublicKey().Bytes(), "sg_team", 1, "audit", 1, key),
		"sealed for another conversation":  w.seal(w.audit.PublicKey().Bytes(), "sg_other", 1, "audit", 1, key),
		"sealed for another version":       w.seal(w.audit.PublicKey().Bytes(), "sg_team", 2, "audit", 1, key),
		"sealed as a member copy":          w.seal(w.audit.PublicKey().Bytes(), "sg_team", 1, "alice", 1, key),
	}
	for name, wrap := range bad {
		if err := putWithAuditWrap(w, key, wrap); !errors.Is(err, errs.ErrArgs) {
			t.Fatalf("%s: %v; want ErrArgs", name, err)
		}
	}
	if len(w.store.wraps) != 0 {
		t.Fatal("a refused put stored copies")
	}
	if err := putWithAuditWrap(w, key, w.seal(w.audit.PublicKey().Bytes(), "sg_team", 1, "audit", 1, key)); err != nil {
		t.Fatalf("valid audit copy: %v", err)
	}
}

func TestGroupKeyCommitment(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	// HMAC-SHA256(key = group key, message = "xim-group-key-commit-v1").
	const want = "58058db65a5b76825768d9a22287543c3a83aac9a8cb529b0f111a86e054cb48"
	commitment := groupKeyCommitment(key)
	if hex.EncodeToString(commitment) != want {
		t.Fatalf("commitment = %x; want %s", commitment, want)
	}
	if err := checkGroupKeyCommitment(key, commitment); err != nil {
		t.Fatalf("matching commitment refused: %v", err)
	}
	if err := checkGroupKeyCommitment(key, nil); !errors.Is(err, errs.ErrArgs) {
		t.Fatalf("absent commitment: %v; want ErrArgs", err)
	}
	other := append([]byte(nil), key...)
	other[0] ^= 1
	if err := checkGroupKeyCommitment(other, commitment); !errors.Is(err, errs.ErrArgs) {
		t.Fatalf("commitment for another key: %v; want ErrArgs", err)
	}
}

func TestGroupKeyPutNeedsTheCommitmentOfTheAuditKeyAndMembersGetIt(t *testing.T) {
	w := newGroupKeyWorld(t, "alice", "bob")
	w.enroll("alice")
	w.enroll("bob")
	key := randomKey(t)
	other := randomKey(t)
	put := func(commitment []byte) error {
		req := &chatpb.E2EEKeyGroupPutReq{DeviceID: "d-alice", ConversationID: "sg_team", Version: 1, Reason: "create", AuditKeyVersion: 1,
			AuditWrap: w.seal(w.audit.PublicKey().Bytes(), "sg_team", 1, "audit", 1, key), KeyCommitment: commitment}
		for _, u := range []string{"alice", "bob"} {
			// The members get another key than the audit copy: only the commitment ties them.
			req.Copies = append(req.Copies, &chatpb.E2EEGroupKeyCopy{ConversationID: "sg_team", UserID: u, Version: 1, AekVersion: 1,
				Wrap: w.seal(w.aek[u][0].PublicKey().Bytes(), "sg_team", 1, u, 1, other)})
		}
		_, err := w.srv.E2EEKeyGroupPut(userContext("alice"), req)
		return err
	}
	if err := put(nil); !errors.Is(err, errs.ErrArgs) {
		t.Fatalf("no commitment: %v; want ErrArgs", err)
	}
	if err := put(groupKeyCommitment(other)); !errors.Is(err, errs.ErrArgs) {
		t.Fatalf("commitment to the members' key, not the audit copy's: %v; want ErrArgs", err)
	}
	if err := put(groupKeyCommitment(key)); err != nil {
		t.Fatalf("commitment to the audit copy's key: %v", err)
	}
	// Bob's copy holds another key than the commitment: his client can tell (it checks the
	// commitment listed with the copy).
	resp, err := w.srv.E2EEKeyGroupList(userContext("bob"), &chatpb.E2EEKeyGroupListReq{DeviceID: "d-bob", ConversationID: "sg_team"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Copies) != 1 || hex.EncodeToString(resp.Copies[0].KeyCommitment) != hex.EncodeToString(groupKeyCommitment(key)) {
		t.Fatalf("listed copies = %v; want bob's copy with the commitment", resp.Copies)
	}
}
