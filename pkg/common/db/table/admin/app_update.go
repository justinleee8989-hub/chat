package admin

import (
	"context"
	"time"

	"github.com/openimsdk/tools/db/pagination"
)

// Kinds of entry: a manifest (new JavaScript and assets), or a rollBackToEmbedded directive.
const (
	AppUpdateKindUpdate   = "update"
	AppUpdateKindRollback = "rollback"
)

// Statuses of an entry. Only published entries are served; pausing stops new devices from
// getting it.
const (
	AppUpdateStatusDraft     = "draft"
	AppUpdateStatusPublished = "published"
	AppUpdateStatusPaused    = "paused"
)

// Launch outcomes a device reports for the update it runs.
const (
	AppUpdateLaunchSuccess = "success"
	AppUpdateLaunchFailure = "failure"
)

// AppUpdate is one registered 热更新 entry (app_update), for one channel, platform and runtime
// version: a signed expo-updates manifest or roll-back directive.
type AppUpdate struct {
	ID             string `bson:"_id"` // the manifest's id; any UUID for a directive
	Kind           string `bson:"kind"`
	Channel        string `bson:"channel"`
	Platform       string `bson:"platform"`
	RuntimeVersion string `bson:"runtime_version"`
	Status         string `bson:"status"`
	// RolloutPercent is the share of devices, 0 to 100, that get it; the rest get the next older
	// published entry.
	RolloutPercent int32 `bson:"rollout_percent"`
	// CommitTime is the manifest's createdAt or the directive's commitTime. The newest published
	// entry wins.
	CommitTime time.Time `bson:"commit_time"`
	// Body is the manifest or directive JSON exactly as signed, and Signature its expo-signature.
	Body      string   `bson:"body"`
	Signature string   `bson:"signature"`
	AssetKeys []string `bson:"asset_keys"`
	Message   string   `bson:"message"`

	LaunchSuccess int64 `bson:"launch_success"`
	LaunchFailure int64 `bson:"launch_failure"`

	CreatedBy   string    `bson:"created_by"`
	CreateTime  time.Time `bson:"create_time"`
	UpdateTime  time.Time `bson:"update_time"`
	PublishTime time.Time `bson:"publish_time"`
}

// AppUpdateFilter narrows SearchAppUpdate; empty fields match everything.
type AppUpdateFilter struct {
	Channel        string
	Platform       string
	RuntimeVersion string
	Status         string
}

type AppUpdateInterface interface {
	Create(ctx context.Context, u *AppUpdate) error
	// Take is one entry with its body.
	Take(ctx context.Context, id string) (*AppUpdate, error)
	// Published is the newest published entries for a channel, platform and runtime version,
	// without bodies: only what picking one needs.
	Published(ctx context.Context, channel, platform, runtimeVersion string, limit int64) ([]*AppUpdate, error)
	// Search is a page of entries, newest registered first, without bodies.
	Search(ctx context.Context, filter AppUpdateFilter, page pagination.Pagination) (int64, []*AppUpdate, error)
	Update(ctx context.Context, id string, update map[string]any) error
	// ReportLaunch counts a device's launch outcome once per device, update and outcome; whether
	// it was counted now. Unknown updates are dropped.
	ReportLaunch(ctx context.Context, updateID, deviceID, status string) (bool, error)
}
