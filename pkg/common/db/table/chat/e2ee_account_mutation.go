package chat

import (
	"context"
	"time"
)

const (
	E2EEMutationRegister = "register"
	E2EEMutationRevoke   = "revoke"
	// E2EEMutationReset replaces the account signing key after the recovery code and every device
	// were lost: it revokes the devices it lists, and completing it installs the new signing key.
	E2EEMutationReset = "reset"
)

type E2EEAccountResetPlan struct {
	SSKPublicKey []byte    `bson:"ssk_pub"`
	DeviceIDs    []string  `bson:"device_ids"`
	At           time.Time `bson:"at"`
}

type E2EEDeviceRegistration struct {
	UserID              string    `bson:"user_id"`
	DeviceID            string    `bson:"device_id"`
	DSKPublicKey        []byte    `bson:"dsk_pub"`
	EncryptionPublicKey []byte    `bson:"enc_pub"`
	Certificate         []byte    `bson:"cert"`
	Platform            string    `bson:"platform"`
	CreatedAt           time.Time `bson:"created_at"`
	UpdatedAt           time.Time `bson:"updated_at"`
}

type E2EEAccountMutation struct {
	ExpectedRevision int64                    `bson:"expected_revision"`
	ID               string                   `bson:"id"`
	Kind             string                   `bson:"kind"`
	ExpectedVersion  int64                    `bson:"expected_version"`
	ExpectedSSK      []byte                   `bson:"expected_ssk"`
	Registrations    []E2EEDeviceRegistration `bson:"registrations"`
	Revocations      []E2EERevocation         `bson:"revocations"`
	Reset            *E2EEAccountResetPlan    `bson:"reset,omitempty"`
	CreatedAt        time.Time                `bson:"created_at"`
}

type E2EERejectedMutation struct {
	ID   string `bson:"id"`
	Code int    `bson:"code"`
}

type E2EEAccountMutationState struct {
	Rejected  []E2EERejectedMutation `bson:"rejected_mutations"`
	Pending   []E2EEAccountMutation  `bson:"pending_mutations"`
	Completed []string               `bson:"completed_mutations"`
}

type E2EEAccountMutationStore interface {
	RejectAccountMutation(ctx context.Context, userID, mutationID string, code int) error
	TakeAccountMutation(ctx context.Context, userID string) (E2EEAccountMutationState, error)
	BeginAccountMutation(ctx context.Context, userID string, mutation E2EEAccountMutation) (bool, error)
	CompleteAccountMutation(ctx context.Context, userID, mutationID string) error
}
