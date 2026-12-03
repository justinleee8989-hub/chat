package chat

import (
	"context"
	"time"
)

// Plaintext evidence explicitly disclosed by the reporter. Never log this record.
type E2EEReport struct {
	ID             string `bson:"_id"`
	Reporter       string `bson:"reporter"`
	ConversationID string `bson:"conversation_id"`
	KeyVersion     int64  `bson:"key_version"`
	MessageID      string `bson:"message_id"`
	SenderUserID   string `bson:"sender_user_id"`
	SenderDeviceID string `bson:"sender_device_id"`
	Reason         string `bson:"reason"`
	// The sealed message as OpenIM carried it, and its opened body (never logged).
	Envelope     []byte    `bson:"envelope"`
	DSKPublicKey []byte    `bson:"dsk_pub"`
	Payload      []byte    `bson:"payload"`
	CreatedAt    time.Time `bson:"created_at"`
}

func (E2EEReport) TableName() string { return "e2ee_report" }

type E2EEReportStore interface {
	PutReport(ctx context.Context, report E2EEReport) error
}
