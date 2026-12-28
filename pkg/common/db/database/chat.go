// Copyright © 2023 OpenIM open source community. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package database

import (
	"context"
	"time"

	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/db/pagination"
	"github.com/openimsdk/tools/db/tx"

	"github.com/openimsdk/chat/pkg/common/constant"
	admindb "github.com/openimsdk/chat/pkg/common/db/model/admin"
	"github.com/openimsdk/chat/pkg/common/db/model/chat"
	"github.com/openimsdk/chat/pkg/common/db/table/admin"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/common/password"
)

type ChatDatabaseInterface interface {
	GetUser(ctx context.Context, userID string) (account *chatdb.Account, err error)
	UpdateUseInfo(ctx context.Context, userID string, attribute map[string]any, updateCred, delCred []*chatdb.Credential) (err error)
	FindAttribute(ctx context.Context, userIDs []string) ([]*chatdb.Attribute, error)
	FindAttributeByAccount(ctx context.Context, accounts []string) ([]*chatdb.Attribute, error)
	TakeAttributeByPhone(ctx context.Context, areaCode string, phoneNumber string) (*chatdb.Attribute, error)
	TakeAttributeByEmail(ctx context.Context, Email string) (*chatdb.Attribute, error)
	TakeAttributeByAccount(ctx context.Context, account string) (*chatdb.Attribute, error)
	TakeAttributeByUserID(ctx context.Context, userID string) (*chatdb.Attribute, error)
	TakeAccount(ctx context.Context, userID string) (*chatdb.Account, error)
	TakeCredentialByAccount(ctx context.Context, account string) (*chatdb.Credential, error)
	TakeCredentialsByUserID(ctx context.Context, userID string) ([]*chatdb.Credential, error)
	TakeLastVerifyCode(ctx context.Context, account string) (*chatdb.VerifyCode, error)
	Search(ctx context.Context, normalUser int32, keyword string, gender int32, pagination pagination.Pagination) (int64, []*chatdb.Attribute, error)
	// SearchExact is Search for ordinary users: exact user ID, account or phone number only.
	SearchExact(ctx context.Context, normalUser int32, keyword string, gender int32, pagination pagination.Pagination) (int64, []*chatdb.Attribute, error)
	SearchUser(ctx context.Context, keyword string, userIDs []string, genders []int32, pagination pagination.Pagination) (int64, []*chatdb.Attribute, error)
	CountVerifyCodeRange(ctx context.Context, account string, start time.Time, end time.Time) (int64, error)
	AddVerifyCode(ctx context.Context, verifyCode *chatdb.VerifyCode, fn func() error) error
	UpdateVerifyCodeIncrCount(ctx context.Context, id string) error
	TryIncrementVerifyCodeAttempt(ctx context.Context, id string, limit int) (bool, error)
	TryAcceptVerifyCode(ctx context.Context, id string, code string, limit int, nonce string) (bool, error)
	ConsumeVerifyCodeForOperation(ctx context.Context, id, account, code, operation string, limit int, now time.Time) (bool, error)
	ReserveVerifyCodeSend(ctx context.Context, account string, now time.Time, window time.Duration, max int, reservationID string) (bool, error)
	ReleaseVerifyCodeSend(ctx context.Context, account string, reservationID string) error
	DelVerifyCode(ctx context.Context, id string) error
	// RegisterUser, UpdatePassword and UpdatePasswordAndDeleteVerifyCode take the password the
	// client sent and store only password.Hash of it.
	RegisterUser(ctx context.Context, register *chatdb.Register, account *chatdb.Account, attribute *chatdb.Attribute, credentials []*chatdb.Credential) error
	LoginRecord(ctx context.Context, record *chatdb.UserLoginRecord, verifyCodeID *string) error
	UpdatePassword(ctx context.Context, userID string, sent string) error
	UpdatePasswordAndDeleteVerifyCode(ctx context.Context, userID string, sent string, codeID string) error
	// HashLegacyPasswords hashes the passwords stored before they were hashed; a one-off step at
	// startup.
	HashLegacyPasswords(ctx context.Context) error
	NewUserCountTotal(ctx context.Context, before *time.Time) (int64, error)
	UserLoginCountTotal(ctx context.Context, before *time.Time) (int64, error)
	UserLoginCountRangeEverydayTotal(ctx context.Context, start *time.Time, end *time.Time) (map[string]int64, int64, error)
	DelUserAccount(ctx context.Context, userIDs []string) error
	AddFeedback(ctx context.Context, feedback *chatdb.Feedback) error
	CountFeedbackSince(ctx context.Context, userID string, since time.Time) (int64, error)
	LatestLogins(ctx context.Context, userID string, since time.Time) ([]*chatdb.UserLoginRecord, error)
	AddLoginRecords(ctx context.Context, records ...*chatdb.UserLoginRecord) error
	FindDueDeletion(ctx context.Context, before int64, limit int64) ([]string, error)
}

func NewChatDatabase(cli *mongoutil.Client) (ChatDatabaseInterface, error) {
	register, err := chat.NewRegister(cli.GetDB())
	if err != nil {
		return nil, err
	}
	account, err := chat.NewAccount(cli.GetDB())
	if err != nil {
		return nil, err
	}
	attribute, err := chat.NewAttribute(cli.GetDB())
	if err != nil {
		return nil, err
	}
	credential, err := chat.NewCredential(cli.GetDB())
	if err != nil {
		return nil, err
	}
	userLoginRecord, err := chat.NewUserLoginRecord(cli.GetDB())
	if err != nil {
		return nil, err
	}
	verifyCode, err := chat.NewVerifyCode(cli.GetDB())
	if err != nil {
		return nil, err
	}
	verifyCodeSendLimiter, err := chat.NewVerifyCodeSendLimiter(cli.GetDB())
	if err != nil {
		return nil, err
	}
	forbiddenAccount, err := admindb.NewForbiddenAccount(cli.GetDB())
	if err != nil {
		return nil, err
	}
	feedback, err := chat.NewFeedback(cli.GetDB())
	if err != nil {
		return nil, err
	}
	return &ChatDatabase{
		tx:                    cli.GetTx(),
		register:              register,
		account:               account,
		attribute:             attribute,
		credential:            credential,
		userLoginRecord:       userLoginRecord,
		verifyCode:            verifyCode,
		verifyCodeSendLimiter: verifyCodeSendLimiter,
		forbiddenAccount:      forbiddenAccount,
		feedback:              feedback,
	}, nil
}

type ChatDatabase struct {
	tx                    tx.Tx
	register              chatdb.RegisterInterface
	account               chatdb.AccountInterface
	attribute             chatdb.AttributeInterface
	credential            chatdb.CredentialInterface
	userLoginRecord       chatdb.UserLoginRecordInterface
	verifyCode            chatdb.VerifyCodeInterface
	verifyCodeSendLimiter chatdb.VerifyCodeSendLimiterInterface
	forbiddenAccount      admin.ForbiddenAccountInterface
	feedback              chatdb.FeedbackInterface
}

func (o *ChatDatabase) AddFeedback(ctx context.Context, feedback *chatdb.Feedback) error {
	return o.feedback.Create(ctx, feedback)
}

func (o *ChatDatabase) CountFeedbackSince(ctx context.Context, userID string, since time.Time) (int64, error) {
	return o.feedback.CountSince(ctx, userID, since)
}

func (o *ChatDatabase) LatestLogins(ctx context.Context, userID string, since time.Time) ([]*chatdb.UserLoginRecord, error) {
	return o.userLoginRecord.Latest(ctx, userID, since)
}

func (o *ChatDatabase) AddLoginRecords(ctx context.Context, records ...*chatdb.UserLoginRecord) error {
	return o.userLoginRecord.Create(ctx, records...)
}

func (o *ChatDatabase) FindDueDeletion(ctx context.Context, before int64, limit int64) ([]string, error) {
	return o.attribute.FindDueDeletion(ctx, before, limit)
}

func (o *ChatDatabase) GetUser(ctx context.Context, userID string) (account *chatdb.Account, err error) {
	return o.account.Take(ctx, userID)
}

func (o *ChatDatabase) UpdateUseInfo(ctx context.Context, userID string, attribute map[string]any, updateCred, delCred []*chatdb.Credential) (err error) {
	return o.tx.Transaction(ctx, func(ctx context.Context) error {
		if err = o.attribute.Update(ctx, userID, attribute); err != nil {
			return err
		}
		for _, credential := range updateCred {
			if err = o.credential.CreateOrUpdateAccount(ctx, credential); err != nil {
				return err
			}
		}
		if err = o.credential.DeleteByUserIDType(ctx, delCred...); err != nil {
			return err
		}
		return nil
	})
}

func (o *ChatDatabase) FindAttribute(ctx context.Context, userIDs []string) ([]*chatdb.Attribute, error) {
	return o.attribute.Find(ctx, userIDs)
}

func (o *ChatDatabase) FindAttributeByAccount(ctx context.Context, accounts []string) ([]*chatdb.Attribute, error) {
	return o.attribute.FindAccount(ctx, accounts)
}

func (o *ChatDatabase) TakeAttributeByPhone(ctx context.Context, areaCode string, phoneNumber string) (*chatdb.Attribute, error) {
	return o.attribute.TakePhone(ctx, areaCode, phoneNumber)
}

func (o *ChatDatabase) TakeAttributeByEmail(ctx context.Context, email string) (*chatdb.Attribute, error) {
	return o.attribute.TakeEmail(ctx, email)
}

func (o *ChatDatabase) TakeAttributeByAccount(ctx context.Context, account string) (*chatdb.Attribute, error) {
	return o.attribute.TakeAccount(ctx, account)
}

func (o *ChatDatabase) TakeAttributeByUserID(ctx context.Context, userID string) (*chatdb.Attribute, error) {
	return o.attribute.Take(ctx, userID)
}

func (o *ChatDatabase) TakeLastVerifyCode(ctx context.Context, account string) (*chatdb.VerifyCode, error) {
	return o.verifyCode.TakeLast(ctx, account)
}

func (o *ChatDatabase) TakeAccount(ctx context.Context, userID string) (*chatdb.Account, error) {
	return o.account.Take(ctx, userID)
}

func (o *ChatDatabase) TakeCredentialByAccount(ctx context.Context, account string) (*chatdb.Credential, error) {
	return o.credential.TakeAccount(ctx, account)
}

func (o *ChatDatabase) TakeCredentialsByUserID(ctx context.Context, userID string) ([]*chatdb.Credential, error) {
	return o.credential.Find(ctx, userID)
}

func (o *ChatDatabase) Search(ctx context.Context, normalUser int32, keyword string, genders int32, pagination pagination.Pagination) (total int64, attributes []*chatdb.Attribute, err error) {
	var forbiddenIDs []string
	if int(normalUser) == constant.NormalUser {
		forbiddenIDs, err = o.forbiddenAccount.FindAllIDs(ctx)
		if err != nil {
			return 0, nil, err
		}
	}
	total, totalUser, err := o.attribute.SearchNormalUser(ctx, keyword, forbiddenIDs, genders, pagination)
	if err != nil {
		return 0, nil, err
	}
	return total, totalUser, nil
}

func (o *ChatDatabase) SearchExact(ctx context.Context, normalUser int32, keyword string, genders int32, pagination pagination.Pagination) (int64, []*chatdb.Attribute, error) {
	var forbiddenIDs []string
	if int(normalUser) == constant.NormalUser {
		var err error
		forbiddenIDs, err = o.forbiddenAccount.FindAllIDs(ctx)
		if err != nil {
			return 0, nil, err
		}
	}
	return o.attribute.SearchExactUser(ctx, keyword, forbiddenIDs, genders, pagination)
}

func (o *ChatDatabase) SearchUser(ctx context.Context, keyword string, userIDs []string, genders []int32, pagination pagination.Pagination) (int64, []*chatdb.Attribute, error) {
	return o.attribute.SearchUser(ctx, keyword, userIDs, genders, pagination)
}

func (o *ChatDatabase) CountVerifyCodeRange(ctx context.Context, account string, start time.Time, end time.Time) (int64, error) {
	return o.verifyCode.RangeNum(ctx, account, start, end)
}

func (o *ChatDatabase) AddVerifyCode(ctx context.Context, verifyCode *chatdb.VerifyCode, fn func() error) error {
	return o.tx.Transaction(ctx, func(ctx context.Context) error {
		if err := o.verifyCode.Add(ctx, []*chatdb.VerifyCode{verifyCode}); err != nil {
			return err
		}
		if fn != nil {
			return fn()
		}
		return nil
	})
}

func (o *ChatDatabase) UpdateVerifyCodeIncrCount(ctx context.Context, id string) error {
	return o.verifyCode.Incr(ctx, id)
}

func (o *ChatDatabase) TryIncrementVerifyCodeAttempt(ctx context.Context, id string, limit int) (bool, error) {
	return o.verifyCode.TryIncrementAttempt(ctx, id, limit)
}

func (o *ChatDatabase) TryAcceptVerifyCode(ctx context.Context, id string, code string, limit int, nonce string) (bool, error) {
	return o.verifyCode.TryAcceptCode(ctx, id, code, limit, nonce)
}

func (o *ChatDatabase) ReserveVerifyCodeSend(ctx context.Context, account string, now time.Time, window time.Duration, max int, reservationID string) (bool, error) {
	return o.verifyCodeSendLimiter.Reserve(ctx, account, now, window, max, reservationID)
}

func (o *ChatDatabase) ReleaseVerifyCodeSend(ctx context.Context, account string, reservationID string) error {
	return o.verifyCodeSendLimiter.Release(ctx, account, reservationID)
}

func (o *ChatDatabase) DelVerifyCode(ctx context.Context, id string) error {
	return o.verifyCode.Delete(ctx, id)
}

func (o *ChatDatabase) RegisterUser(ctx context.Context, register *chatdb.Register, account *chatdb.Account, attribute *chatdb.Attribute, credentials []*chatdb.Credential) error {
	// An account signed up by code alone has no password.
	stored := *account
	if stored.Password != "" {
		hash, err := password.Hash(stored.Password)
		if err != nil {
			return err
		}
		stored.Password = hash
	}
	return o.tx.Transaction(ctx, func(ctx context.Context) error {
		if err := o.register.Create(ctx, register); err != nil {
			return err
		}
		if err := o.account.Create(ctx, &stored); err != nil {
			return err
		}
		if err := o.attribute.Create(ctx, attribute); err != nil {
			return err
		}
		if err := o.credential.Create(ctx, credentials...); err != nil {
			return err
		}
		return nil
	})
}

func (o *ChatDatabase) LoginRecord(ctx context.Context, record *chatdb.UserLoginRecord, verifyCodeID *string) error {
	return o.tx.Transaction(ctx, func(ctx context.Context) error {
		if err := o.userLoginRecord.Create(ctx, record); err != nil {
			return err
		}
		if verifyCodeID != nil {
			if err := o.verifyCode.Delete(ctx, *verifyCodeID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (o *ChatDatabase) UpdatePassword(ctx context.Context, userID string, sent string) error {
	hash, err := password.Hash(sent)
	if err != nil {
		return err
	}
	return o.account.UpdatePassword(ctx, userID, hash)
}

func (o *ChatDatabase) UpdatePasswordAndDeleteVerifyCode(ctx context.Context, userID string, sent string, codeID string) error {
	hash, err := password.Hash(sent)
	if err != nil {
		return err
	}
	return o.tx.Transaction(ctx, func(ctx context.Context) error {
		if err := o.account.UpdatePassword(ctx, userID, hash); err != nil {
			return err
		}
		if codeID == "" {
			return nil
		}
		if err := o.verifyCode.Delete(ctx, codeID); err != nil {
			return err
		}
		return nil
	})
}

func (o *ChatDatabase) HashLegacyPasswords(ctx context.Context) error {
	return o.account.HashLegacyPasswords(ctx, password.Hash)
}

func (o *ChatDatabase) NewUserCountTotal(ctx context.Context, before *time.Time) (int64, error) {
	return o.register.CountTotal(ctx, before)
}

func (o *ChatDatabase) UserLoginCountTotal(ctx context.Context, before *time.Time) (int64, error) {
	return o.userLoginRecord.CountTotal(ctx, before)
}

func (o *ChatDatabase) UserLoginCountRangeEverydayTotal(ctx context.Context, start *time.Time, end *time.Time) (map[string]int64, int64, error) {
	return o.userLoginRecord.CountRangeEverydayTotal(ctx, start, end)
}

func (o *ChatDatabase) DelUserAccount(ctx context.Context, userIDs []string) error {
	return o.tx.Transaction(ctx, func(ctx context.Context) error {
		if err := o.register.Delete(ctx, userIDs); err != nil {
			return err
		}
		if err := o.account.Delete(ctx, userIDs); err != nil {
			return err
		}
		if err := o.attribute.Delete(ctx, userIDs); err != nil {
			return err
		}
		// The email and phone number are free to register again.
		return o.credential.Delete(ctx, userIDs)
	})
}

func (o *ChatDatabase) ConsumeVerifyCodeForOperation(ctx context.Context, id, account, code, operation string, limit int, now time.Time) (bool, error) {
	return o.verifyCode.ConsumeForOperation(ctx, id, account, code, operation, limit, now)
}
