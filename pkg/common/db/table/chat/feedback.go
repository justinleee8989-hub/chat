package chat

import (
	"context"
	"time"
)

// Feedback is what a user sent from 帮助与反馈 → 意见反馈.
type Feedback struct {
	UserID     string    `bson:"user_id"`
	Content    string    `bson:"content"`
	Images     []string  `bson:"images"`
	AppVersion string    `bson:"app_version"`
	System     string    `bson:"system"`
	Platform   int32     `bson:"platform"`
	CreateTime time.Time `bson:"create_time"`
}

func (Feedback) TableName() string {
	return "feedback"
}

type FeedbackInterface interface {
	Create(ctx context.Context, feedback *Feedback) error
	// CountSince counts a user's feedback since a time, to keep one user from flooding it.
	CountSince(ctx context.Context, userID string, since time.Time) (int64, error)
}
