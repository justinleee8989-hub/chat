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

package chat

import (
	"context"
	"time"
)

const (
	E2EEDeviceActive     int32 = 1
	E2EEDeviceRevoked    int32 = 2
	E2EEDeviceInactive   int32 = 3
	E2EEMaxActiveDevices int32 = 10
)

const E2EEDeviceInactivity = 90 * 24 * time.Hour

type E2EEDevice struct {
	LastSeenAt          time.Time `bson:"last_seen_at"`
	AcknowledgedShares  []int64   `bson:"acknowledged_shares"`
	KeyVersion          int64     `bson:"key_version"`
	UserID              string    `bson:"user_id"`
	DeviceID            string    `bson:"device_id"`
	DSKPublicKey        []byte    `bson:"dsk_pub"`
	EncryptionPublicKey []byte    `bson:"enc_pub"`
	Certificate         []byte    `bson:"cert"`
	Platform            string    `bson:"platform"`
	Slot                int32     `bson:"slot"`
	Status              int32     `bson:"status"`
	CreatedAt           time.Time `bson:"created_at"`
	UpdatedAt           time.Time `bson:"updated_at"`
}

func (E2EEDevice) TableName() string { return "e2ee_device" }

type E2EERevocation struct {
	UserID    string    `bson:"user_id"`
	DeviceID  string    `bson:"device_id"`
	Signature []byte    `bson:"sig"`
	CreatedAt time.Time `bson:"created_at"`
}

func (E2EERevocation) TableName() string { return "e2ee_revocation" }

type E2EEDeviceAuthority interface {
	TouchActiveDevice(ctx context.Context, userID, deviceID string) error
	CheckActiveDevice(ctx context.Context, userID, deviceID string) error
	RegisterDevice(ctx context.Context, device E2EEDevice) error
	FindDevices(ctx context.Context, userIDs []string) ([]E2EEDevice, error)
	FindRevocations(ctx context.Context, userIDs []string) ([]E2EERevocation, error)
	RevokeDevice(ctx context.Context, record E2EERevocation) error
	// MarkDevicesRevoked revokes devices without a signed record (an account reset: the signing
	// key that would sign one is lost). Peers bound them by the replaced signing key instead.
	MarkDevicesRevoked(ctx context.Context, userID string, deviceIDs []string) error
}
