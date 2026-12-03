package chat

import (
	"bytes"
	"context"
	"encoding/hex"
	"math"
	"slices"

	"github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/errs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func (s *E2EEAccounts) TakeAccountMutation(ctx context.Context, userID string) (chat.E2EEAccountMutationState, error) {
	return mongoutil.FindOne[chat.E2EEAccountMutationState](ctx, s.coll, bson.M{"user_id": userID},
		options.FindOne().SetProjection(bson.M{"pending_mutations": 1, "completed_mutations": 1, "rejected_mutations": 1}))
}

func validAccountMutation(userID string, m chat.E2EEAccountMutation) bool {
	hash, err := hex.DecodeString(m.ID)
	if userID == "" || err != nil || len(hash) != 32 || hex.EncodeToString(hash) != m.ID ||
		m.ExpectedRevision < 1 || m.ExpectedRevision == math.MaxInt64 || m.ExpectedVersion < 1 || m.ExpectedVersion == math.MaxInt64 || len(m.ExpectedSSK) != 32 || m.CreatedAt.IsZero() ||
		m.Registrations == nil || m.Revocations == nil {
		return false
	}
	if m.Kind != chat.E2EEMutationReset && m.Reset != nil {
		return false
	}
	switch m.Kind {
	case chat.E2EEMutationReset:
		r := m.Reset
		if len(m.Registrations) != 0 || len(m.Revocations) != 0 || r == nil || len(r.SSKPublicKey) != 32 || bytes.Equal(r.SSKPublicKey, m.ExpectedSSK) || r.At.IsZero() || r.DeviceIDs == nil {
			return false
		}
		for _, id := range r.DeviceIDs {
			if id == "" {
				return false
			}
		}
		return true
	case chat.E2EEMutationRegister:
		if len(m.Registrations) != 1 || len(m.Revocations) != 0 {
			return false
		}
		d := m.Registrations[0]
		return d.UserID == userID && d.DeviceID != "" && len(d.DSKPublicKey) == 32 && len(d.EncryptionPublicKey) == 32 && len(d.Certificate) > 0 && d.Platform != "" && !d.CreatedAt.IsZero() && !d.UpdatedAt.IsZero()
	case chat.E2EEMutationRevoke:
		if len(m.Registrations) != 0 || len(m.Revocations) != 1 {
			return false
		}
		r := m.Revocations[0]
		return r.UserID == userID && r.DeviceID != "" && len(r.Signature) == 64 && !r.CreatedAt.IsZero()
	}
	return false
}

func (s *E2EEAccounts) BeginAccountMutation(ctx context.Context, userID string, mutation chat.E2EEAccountMutation) (bool, error) {
	if !validAccountMutation(userID, mutation) {
		return false, errs.ErrArgs.WrapMsg("invalid durable account mutation")
	}
	set := bson.M{"pending_mutations": []chat.E2EEAccountMutation{mutation}}
	filter := bson.M{
		"user_id": userID, "revision": mutation.ExpectedRevision, "backup_key_version": mutation.ExpectedVersion, "ssk_pub": mutation.ExpectedSSK,
		"pending_mutations": bson.M{"$size": 0}, "completed_mutations": bson.M{"$ne": mutation.ID}, "rejected_mutations.id": bson.M{"$ne": mutation.ID},
	}
	result, err := s.coll.UpdateOne(ctx, filter, bson.M{"$set": set})
	if err != nil {
		return false, errs.Wrap(err)
	}
	return result.MatchedCount == 1, nil
}

// Called only after all idempotent writes in this exact plan have succeeded.
// A late helper cannot clear a newer plan or roll the account version backwards.
func (s *E2EEAccounts) CompleteAccountMutation(ctx context.Context, userID, mutationID string) error {
	state, err := s.TakeAccountMutation(ctx, userID)
	if err != nil {
		return err
	}
	if slices.Contains(state.Completed, mutationID) {
		return nil
	}
	if len(state.Pending) != 1 || state.Pending[0].ID != mutationID {
		return eerrs.ErrKeyVersionStale
	}
	mutation := state.Pending[0]
	if !validAccountMutation(userID, mutation) {
		return errs.ErrArgs.WrapMsg("invalid durable account mutation")
	}
	set := bson.M{"pending_mutations": []chat.E2EEAccountMutation{}, "updated_at": mutation.CreatedAt}
	push := bson.M{"completed_mutations": bson.M{"$each": []string{mutation.ID}, "$slice": -32}}
	if mutation.Kind == chat.E2EEMutationReset {
		// The new signing key takes over in the same write that completes the reset; the old one
		// stays listed so messages its devices signed before the reset still verify.
		set["ssk_pub"] = mutation.Reset.SSKPublicKey
		set["ssk_sig"] = []byte{}
		push["previous_ssks"] = chat.E2EEPreviousSSK{Public: mutation.ExpectedSSK, Until: mutation.Reset.At}
	}

	result, err := s.coll.UpdateOne(ctx, bson.M{
		"user_id": userID, "revision": mutation.ExpectedRevision, "backup_key_version": mutation.ExpectedVersion, "ssk_pub": mutation.ExpectedSSK,
		"pending_mutations.id": mutation.ID,
	}, bson.M{"$set": set, "$inc": bson.M{"revision": 1}, "$push": push})
	if err != nil {
		return errs.Wrap(err)
	}
	if result.MatchedCount == 1 {
		return nil
	}
	state, err = s.TakeAccountMutation(ctx, userID)
	if err != nil {
		return err
	}
	if slices.Contains(state.Completed, mutation.ID) {
		return nil
	}
	return eerrs.ErrKeyVersionStale
}

// Only terminal registration failures may be released. An
// interrupted revocation is always recovered from its durable plan.
func (s *E2EEAccounts) RejectAccountMutation(ctx context.Context, userID, mutationID string, code int) error {
	if code != eerrs.ErrDeviceLimit.Code() && code != eerrs.ErrDeviceRevoked.Code() && code != errs.ErrArgs.Code() {
		return errs.ErrArgs.WrapMsg("invalid account write failure outcome")
	}
	result, err := s.coll.UpdateOne(ctx, bson.M{"user_id": userID, "pending_mutations.id": mutationID, "pending_mutations.kind": chat.E2EEMutationRegister},
		bson.M{"$set": bson.M{"pending_mutations": []chat.E2EEAccountMutation{}}, "$inc": bson.M{"revision": 1},
			"$push": bson.M{"rejected_mutations": bson.M{"$each": []chat.E2EERejectedMutation{{ID: mutationID, Code: code}}, "$slice": -32}}})
	if err != nil {
		return errs.Wrap(err)
	}
	if result.MatchedCount == 1 {
		return nil
	}
	state, err := s.TakeAccountMutation(ctx, userID)
	if err != nil {
		return err
	}
	for _, rejected := range state.Rejected {
		if rejected.ID == mutationID && rejected.Code == code {
			return nil
		}
	}
	return eerrs.ErrKeyVersionStale
}
