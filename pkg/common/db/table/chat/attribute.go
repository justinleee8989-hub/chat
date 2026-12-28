package chat

import (
	"context"
	"time"

	"github.com/openimsdk/tools/db/pagination"
)

type Attribute struct {
	UserID           string    `bson:"user_id"`
	Account          string    `bson:"account"`
	PhoneNumber      string    `bson:"phone_number"`
	AreaCode         string    `bson:"area_code"`
	Email            string    `bson:"email"`
	Nickname         string    `bson:"nickname"`
	FaceURL          string    `bson:"face_url"`
	Gender           int32     `bson:"gender"`
	CreateTime       time.Time `bson:"create_time"`
	ChangeTime       time.Time `bson:"change_time"`
	BirthTime        time.Time `bson:"birth_time"`
	Level            int32     `bson:"level"`
	AllowVibration   int32     `bson:"allow_vibration"`
	AllowBeep        int32     `bson:"allow_beep"`
	AllowAddFriend   int32     `bson:"allow_add_friend"`
	GlobalRecvMsgOpt int32     `bson:"global_recv_msg_opt"`
	RegisterType     int32     `bson:"register_type"`
	// Profile and privacy settings shown in the app's settings. 0 in an Audience field means
	// the account was made before the setting existed; Audience* say how it is read.
	Bio              string `bson:"bio"`
	BirthVisibility  int32  `bson:"birth_visibility"`
	AllowCall        int32  `bson:"allow_call"`
	AllowGroupInvite int32  `bson:"allow_group_invite"`
	// DeleteTime is when an account the user asked to delete goes, in Unix milliseconds; 0 when
	// it is not being deleted. Signing in before then calls it off.
	DeleteTime int64 `bson:"delete_time,omitempty"`
	// AllowLastSeen is who sees when the user was last online (an Audience); LastSeen is that
	// time in Unix milliseconds, kept from OpenIM's online and offline webhooks.
	AllowLastSeen int32 `bson:"allow_last_seen,omitempty"`
	LastSeen      int64 `bson:"last_seen,omitempty"`
	// AutoDelete is the auto-delete time, in seconds, new conversations start with; 0 is off.
	AutoDelete int32 `bson:"auto_delete,omitempty"`
	// Two-step verification: the bcrypt hash of the extra password (its md5), the hint shown at
	// sign-in, the devices that passed it, and the wrong tries since the last right one.
	TwoStepHash     string   `bson:"two_step_hash,omitempty"`
	TwoStepHint     string   `bson:"two_step_hint,omitempty"`
	TwoStepDevices  []string `bson:"two_step_devices,omitempty"`
	TwoStepFails    int32    `bson:"two_step_fails,omitempty"`
	TwoStepFailTime int64    `bson:"two_step_fail_time,omitempty"`
}

func (Attribute) TableName() string {
	return "attributes"
}

type AttributeInterface interface {
	// NewTx(tx any) AttributeInterface
	Create(ctx context.Context, attribute ...*Attribute) error
	Update(ctx context.Context, userID string, data map[string]any) error
	Find(ctx context.Context, userIds []string) ([]*Attribute, error)
	FindAccount(ctx context.Context, accounts []string) ([]*Attribute, error)
	Search(ctx context.Context, keyword string, genders []int32, pagination pagination.Pagination) (int64, []*Attribute, error)
	TakePhone(ctx context.Context, areaCode string, phoneNumber string) (*Attribute, error)
	TakeEmail(ctx context.Context, email string) (*Attribute, error)
	TakeAccount(ctx context.Context, account string) (*Attribute, error)
	Take(ctx context.Context, userID string) (*Attribute, error)
	SearchNormalUser(ctx context.Context, keyword string, forbiddenID []string, gender int32, pagination pagination.Pagination) (int64, []*Attribute, error)
	// SearchExactUser finds users whose user ID, account or phone number equals keyword.
	SearchExactUser(ctx context.Context, keyword string, forbiddenID []string, gender int32, pagination pagination.Pagination) (int64, []*Attribute, error)
	SearchUser(ctx context.Context, keyword string, userIDs []string, genders []int32, pagination pagination.Pagination) (int64, []*Attribute, error)
	Delete(ctx context.Context, userIDs []string) error
	// FindDueDeletion lists accounts whose DeleteTime has come.
	FindDueDeletion(ctx context.Context, before int64, limit int64) ([]string, error)
}
