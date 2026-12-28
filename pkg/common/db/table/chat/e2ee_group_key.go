package chat

import (
	"context"
	"time"
)

// Group-key encryption (react-native-chat docs/openim/XIM_E2EE_GROUP_KEY_DESIGN_2026-12-02.md).
// The server stores only public keys and sealed copies; it can open audit copies, nothing else.

// E2EEAccountKey is one account's key record: the account signing key (SSK) public key, every
// account encryption key (AEK) version the account still holds, and its secrets sealed with the
// recovery code.
type E2EEAccountKey struct {
	UserID    string           `bson:"user_id"`
	SSKPublic []byte           `bson:"ssk_pub"`
	AEKs      []E2EEAccountAEK `bson:"aeks"`
	Sealed    []byte           `bson:"sealed"`
	CreatedAt time.Time        `bson:"created_at"`
	UpdatedAt time.Time        `bson:"updated_at"`
}

func (E2EEAccountKey) TableName() string { return "e2ee_account_key" }

type E2EEAccountAEK struct {
	Version   int64     `bson:"version"`
	Public    []byte    `bson:"public"`
	Signature []byte    `bson:"signature"`
	CreatedAt time.Time `bson:"created_at"`
}

// Current is the newest AEK version; group keys are always sealed to it.
func (a E2EEAccountKey) Current() E2EEAccountAEK {
	if len(a.AEKs) == 0 {
		return E2EEAccountAEK{}
	}
	return a.AEKs[len(a.AEKs)-1]
}

// Oldest is the oldest AEK version the account still holds; copies sealed to older versions
// (before an account reset) can no longer be opened.
func (a E2EEAccountKey) Oldest() int64 {
	if len(a.AEKs) == 0 {
		return 0
	}
	return a.AEKs[0].Version
}

// E2EEGroupKeyMember is who a group-key version was sealed to, at which AEK version.
type E2EEGroupKeyMember struct {
	UserID     string `bson:"user_id"`
	AEKVersion int64  `bson:"aek_version"`
}

type E2EEGroupKey struct {
	ConversationID  string `bson:"conversation_id"`
	Version         int64  `bson:"version"`
	CreatedBy       string `bson:"created_by"`
	CreatedDevice   string `bson:"created_device"`
	Reason          string `bson:"reason"`
	AuditKeyVersion int64  `bson:"audit_key_version"`
	AuditWrap       []byte `bson:"audit_wrap"`
	// KeyCommitment is HMAC-SHA256(group key, "xim-group-key-commit-v1"), checked against the
	// audit copy on put. Every version has one.
	KeyCommitment []byte               `bson:"key_commitment"`
	Members       []E2EEGroupKeyMember `bson:"members"`
	CreatedAt     time.Time            `bson:"created_at"`
}

func (E2EEGroupKey) TableName() string { return "e2ee_group_key" }

type E2EEGroupKeyWrap struct {
	ConversationID string    `bson:"conversation_id"`
	Version        int64     `bson:"version"`
	UserID         string    `bson:"user_id"`
	AEKVersion     int64     `bson:"aek_version"`
	Wrap           []byte    `bson:"wrap"`
	SentBy         string    `bson:"sent_by"`
	CreatedAt      time.Time `bson:"created_at"`
}

func (E2EEGroupKeyWrap) TableName() string { return "e2ee_group_key_wrap" }

const (
	E2EEAuditPending  = "pending"
	E2EEAuditApproved = "approved"
	E2EEAuditRejected = "rejected"
)

// E2EEAuditRequest is one audit request and everything done under it. It never holds keys or
// message content.
type E2EEAuditRequest struct {
	ID             string         `bson:"request_id"`
	ConversationID string         `bson:"conversation_id"`
	From           time.Time      `bson:"from"`
	To             time.Time      `bson:"to"`
	Reason         string         `bson:"reason"`
	RequestedBy    string         `bson:"requested_by"`
	Status         string         `bson:"status"`
	ReviewedBy     string         `bson:"reviewed_by,omitempty"`
	ReviewedAt     time.Time      `bson:"reviewed_at,omitempty"`
	Uses           []E2EEAuditUse `bson:"uses"`
	CreatedAt      time.Time      `bson:"created_at"`
}

func (E2EEAuditRequest) TableName() string { return "e2ee_audit_request" }

type E2EEAuditUse struct {
	By       string    `bson:"by"`
	At       time.Time `bson:"at"`
	Versions []int64   `bson:"versions"`
}

type E2EEGroupKeyPage struct {
	Wraps []E2EEGroupKeyWrap
	// Next is the conversation to continue from; empty when this was the last page.
	Next string
}

type E2EEGroupKeyStore interface {
	AccountKey(ctx context.Context, userID string) (*E2EEAccountKey, error)
	AccountKeys(ctx context.Context, userIDs []string) ([]E2EEAccountKey, error)
	// CreateAccountKey returns false when the account already has a key record.
	CreateAccountKey(ctx context.Context, key E2EEAccountKey) (created bool, err error)
	// UpdateAccountKey replaces sealed secrets and, when aek is set, appends it; it applies only
	// while the current AEK version is still expectedVersion.
	UpdateAccountKey(ctx context.Context, userID string, expectedVersion int64, aek *E2EEAccountAEK, sealed []byte, now time.Time) (bool, error)
	// ResetAccountKey replaces the signing key and every AEK with one new AEK (an account reset); it
	// applies only while the signing key and current AEK version are still the expected ones.
	ResetAccountKey(ctx context.Context, userID string, expectedSSK []byte, expectedVersion int64, ssk []byte, aek E2EEAccountAEK, sealed []byte, now time.Time) (bool, error)

	LatestGroupKey(ctx context.Context, conversationID string) (*E2EEGroupKey, error)
	GroupKeys(ctx context.Context, conversationID string, versions []int64) ([]E2EEGroupKey, error)
	GroupKeysBetween(ctx context.Context, conversationID string, from, to time.Time) ([]E2EEGroupKey, error)
	// InsertGroupKey returns false when that version already exists.
	InsertGroupKey(ctx context.Context, key E2EEGroupKey) (bool, error)
	// PutWraps stores copies, replacing an existing copy only when it was sealed to an older AEK version.
	PutWraps(ctx context.Context, wraps []E2EEGroupKeyWrap) error
	// AddGroupKeyMembers records that these accounts got a copy of that version after it was made,
	// each with the AEK version of that first copy; an account already listed keeps its entry.
	AddGroupKeyMembers(ctx context.Context, conversationID string, version int64, members []E2EEGroupKeyMember) error
	Wraps(ctx context.Context, conversationID string, version int64) ([]E2EEGroupKeyWrap, error)
	UserWraps(ctx context.Context, userID, conversationID string) ([]E2EEGroupKeyWrap, error)
	UserWrapPage(ctx context.Context, userID, after string, conversations int) (E2EEGroupKeyPage, error)

	CreateAuditRequest(ctx context.Context, request E2EEAuditRequest) error
	AuditRequest(ctx context.Context, id string) (*E2EEAuditRequest, error)
	ReviewAuditRequest(ctx context.Context, id, reviewer, status string, now time.Time) (bool, error)
	RecordAuditUse(ctx context.Context, id string, use E2EEAuditUse) error
}
