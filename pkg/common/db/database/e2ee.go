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

	"github.com/openimsdk/chat/pkg/common/db/model/chat"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/tools/db/mongoutil"
)

type E2EEDatabaseInterface interface {
	chatdb.E2EEReportStore
	chatdb.E2EEDeviceAuthority
	chatdb.E2EEAccountStore
	RunAccountMutation(ctx context.Context, userID string, mutation chatdb.E2EEAccountMutation) error
	RecoverAccountMutations(ctx context.Context, userID string) error
}

type e2eeDatabase struct {
	chatdb.E2EEReportStore
	chatdb.E2EEDeviceAuthority
	chatdb.E2EEAccountStore
}

func NewE2EEDatabase(ctx context.Context, mongo *mongoutil.Client) (E2EEDatabaseInterface, error) {
	devices, err := chat.NewE2EEDevices(ctx, mongo.GetDB())
	if err != nil {
		return nil, err
	}
	accounts, err := chat.NewE2EEAccounts(ctx, mongo.GetDB())
	if err != nil {
		return nil, err
	}
	reports, err := chat.NewE2EEReports(ctx, mongo.GetDB())
	if err != nil {
		return nil, err
	}
	return &e2eeDatabase{
		E2EEReportStore:     reports,
		E2EEDeviceAuthority: devices,
		E2EEAccountStore:    accounts,
	}, nil
}
