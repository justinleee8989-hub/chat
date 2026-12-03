// Copyright © 2023 OpenIM open source community. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package chat

import (
	"context"
	"time"
)

type E2EEAccount struct {
	Revision           int64                  `bson:"revision"`
	RejectedMutations  []E2EERejectedMutation `bson:"rejected_mutations"`
	PendingMutations   []E2EEAccountMutation  `bson:"pending_mutations"`
	CompletedMutations []string               `bson:"completed_mutations"`
	UserID             string                 `bson:"user_id"`
	AMKPublicKey       []byte                 `bson:"amk_pub"`
	AMKVersion         int64                  `bson:"amk_version"`
	SSKPublicKey       []byte                 `bson:"ssk_pub"`
	SSKSignature       []byte                 `bson:"ssk_sig"`
	WrappedAMK         []byte                 `bson:"wrapped_amk"`
	WrappedSSK         []byte                 `bson:"wrapped_ssk"`
	WrappedBackupKey   []byte                 `bson:"wrapped_backup_key"`
	BackupKeyVersion   int64                  `bson:"backup_key_version"`
	PreviousSSKs       []E2EEPreviousSSK      `bson:"previous_ssks"`
	UpdatedAt          time.Time              `bson:"updated_at"`
}

// E2EEPreviousSSK is a signing key an account reset replaced. Devices it certified count only for
// messages sent before Until.
type E2EEPreviousSSK struct {
	Public []byte    `bson:"ssk_pub"`
	Until  time.Time `bson:"until"`
}

func (E2EEAccount) TableName() string { return "e2ee_account" }

type E2EEAccountStore interface {
	E2EEAccountMutationStore
	TakeAccountSnapshot(ctx context.Context, userID string) (E2EEAccount, error)
	CreateAccount(ctx context.Context, account E2EEAccount) (bool, error)
	FindPublicAccounts(ctx context.Context, userIDs []string) ([]E2EEAccount, error)
	TakeAccountState(ctx context.Context, userID string) (E2EEAccount, error)
}
