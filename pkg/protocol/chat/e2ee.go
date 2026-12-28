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
	"strings"
	"unicode/utf8"

	"github.com/openimsdk/tools/errs"
)

const (
	E2EEMaxIDLength = 128
	// The largest E2EE request body: a group-key version sealed to every member of a large group.
	E2EEMaxRequestBody = 2 << 20
)

// ValidE2EEID is the device and account ID rule, for the API's own E2EE requests.
func ValidE2EEID(id string) bool { return validE2EEID(id) }

func validE2EEID(id string) bool {
	return id != "" && utf8.ValidString(id) && utf8.RuneCountInString(id) <= E2EEMaxIDLength &&
		strings.TrimSpace(id) == id && !strings.ContainsAny(id, "#:")
}

const E2EEMaxDirectoryUsers = 100

func (r *E2EEDeviceFindReq) Check() error {
	if r == nil || len(r.UserIDs) == 0 || len(r.UserIDs) > E2EEMaxDirectoryUsers {
		return errs.ErrArgs.WrapMsg("invalid user count")
	}
	seen := make(map[string]bool, len(r.UserIDs))
	for _, id := range r.UserIDs {
		if !validE2EEID(id) || seen[id] {
			return errs.ErrArgs.WrapMsg("invalid or duplicate user ID")
		}
		seen[id] = true
	}
	return nil
}

func (r *E2EEDeviceFindResp) Format() any {
	result := make([]map[string]any, 0, len(r.GetUsers()))
	for _, entry := range r.GetUsers() {
		devices := make([]map[string]any, 0, len(entry.GetDevices()))
		for _, device := range entry.GetDevices() {
			devices = append(devices, map[string]any{"deviceID": device.GetDeviceID(), "dskPubBytes": len(device.GetDskPub()),
				"encPubBytes": len(device.GetEncPub()), "certBytes": len(device.GetCert())})
		}
		revocations := make([]map[string]any, 0, len(entry.GetRevocations()))
		for _, revocation := range entry.GetRevocations() {
			revocations = append(revocations, map[string]any{"deviceID": revocation.GetDeviceID(), "sigBytes": len(revocation.GetSig())})
		}
		result = append(result, map[string]any{"userID": entry.GetUserID(),
			"amkPubBytes": len(entry.GetAmkPub()), "sskPubBytes": len(entry.GetSskPub()), "sskSigBytes": len(entry.GetSskSig()),
			"devices": devices, "revocations": revocations, "previousSsks": len(entry.GetPreviousSsks())})
	}
	return result
}

func (r *E2EESessionApproveReq) Check() error {
	if r == nil || r.Token == "" || len(r.Token) > 4<<10 || !validE2EEID(r.DeviceID) || len(r.Signature) != 64 {
		return errs.ErrArgs.WrapMsg("invalid session approval")
	}
	return nil
}

func (r *E2EESessionApproveReq) Format() any {
	return map[string]any{"deviceID": r.GetDeviceID(), "signatureBytes": len(r.GetSignature())}
}

func (r *E2EEDeviceRegisterReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || !validE2EEID(r.Platform) || len(r.DskPub) != 32 ||
		len(r.EncPub) != 32 || len(r.Cert) == 0 || len(r.Cert) > 4<<10 || r.IssuedAt <= 0 {
		return errs.ErrArgs.WrapMsg("invalid device registration")
	}
	return nil
}

func (r *E2EEDeviceRegisterReq) Format() any {
	return map[string]any{"deviceID": r.GetDeviceID(), "dskPubBytes": len(r.GetDskPub()),
		"encPubBytes": len(r.GetEncPub()), "certBytes": len(r.GetCert())}
}

func (r *E2EEDeviceRevokeReq) Check() error {
	if r == nil || !validE2EEID(r.DeviceID) || !validE2EEID(r.TargetDeviceID) || len(r.Sig) != 64 || r.CreatedAt <= 0 {
		return errs.ErrArgs.WrapMsg("invalid device revocation")
	}
	return nil
}

func (r *E2EEDeviceRevokeReq) Format() any {
	return map[string]any{"deviceID": r.GetDeviceID(), "targetDeviceID": r.GetTargetDeviceID(), "sigBytes": len(r.GetSig())}
}

const (
	E2EEMaxUploadPackages  = 100
	E2EEMaxKeyPackageBytes = 4 << 10
)
