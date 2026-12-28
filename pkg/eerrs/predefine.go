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

package eerrs

import "github.com/openimsdk/tools/errs"

// OpenIM's codes for a single chat the peer does not accept (msg verify.go), so the client
// says the same thing whichever server refused: blocked by the peer, or not the peer's friend.
var (
	ErrBlockedByPeer  = errs.NewCodeError(1302, "BlockedByPeer")
	ErrNotPeersFriend = errs.NewCodeError(1303, "NotPeersFriend")
)

var (
	ErrPassword                 = errs.NewCodeError(20001, "PasswordError")
	ErrAccountNotFound          = errs.NewCodeError(20002, "AccountNotFound")
	ErrPhoneAlreadyRegister     = errs.NewCodeError(20003, "PhoneAlreadyRegister")
	ErrAccountAlreadyRegister   = errs.NewCodeError(20004, "AccountAlreadyRegister")
	ErrVerifyCodeSendFrequently = errs.NewCodeError(20005, "VerifyCodeSendFrequently")
	ErrVerifyCodeNotMatch       = errs.NewCodeError(20006, "VerifyCodeNotMatch")
	ErrVerifyCodeExpired        = errs.NewCodeError(20007, "VerifyCodeExpired")
	ErrVerifyCodeMaxCount       = errs.NewCodeError(20008, "VerifyCodeMaxCount")
	ErrVerifyCodeUsed           = errs.NewCodeError(20009, "VerifyCodeUsed")
	ErrInvitationCodeUsed       = errs.NewCodeError(20010, "InvitationCodeUsed")
	ErrInvitationNotFound       = errs.NewCodeError(20011, "InvitationNotFound")
	ErrForbidden                = errs.NewCodeError(20012, "Forbidden")
	ErrRefuseFriend             = errs.NewCodeError(20013, "RefuseFriend")
	ErrEmailAlreadyRegister     = errs.NewCodeError(20014, "EmailAlreadyRegister")

	ErrTokenNotExist = errs.NewCodeError(20101, "ErrTokenNotExist")

	// Codes the app tells apart: each is one thing for the user to know, put into words by the app
	// in its own language. A code keeps its meaning once used; a new meaning takes a new code.
	ErrFeatureDisabled   = errs.NewCodeError(20201, "FeatureDisabled")   // calls, message extras or read receipts are not set up on this server
	ErrRetryLater        = errs.NewCodeError(20202, "RetryLater")        // busy or not ready yet; the same request may work shortly
	ErrCallBusy          = errs.NewCodeError(20203, "CallBusy")          // the other user is in another call
	ErrCallEnded         = errs.NewCodeError(20204, "CallEnded")         // the call changed state or ended meanwhile
	ErrMessageConflict   = errs.NewCodeError(20205, "MessageConflict")   // the message was changed since the client read it
	ErrReadReceiptLimit  = errs.NewCodeError(20206, "ReadReceiptLimit")  // the group is too large for per-member read details
	ErrRefuseCall        = errs.NewCodeError(20207, "RefuseCall")        // the callee does not take calls from the caller
	ErrRefuseGroupInvite = errs.NewCodeError(20208, "RefuseGroupInvite") // an invited user does not let the inviter add them to a group
	ErrOwnsGroups        = errs.NewCodeError(20209, "OwnsGroups")        // the account still owns groups; they are handed over or dismissed first
	ErrNoEmail           = errs.NewCodeError(20210, "NoEmail")           // the account has no email to send a code to
	ErrTwoStepRequired   = errs.NewCodeError(20211, "TwoStepRequired")   // the extra password is needed to sign in on this device; errDlt is its hint
	ErrTwoStepWrong      = errs.NewCodeError(20212, "TwoStepWrong")      // the extra password is wrong
	ErrTwoStepLocked     = errs.NewCodeError(20213, "TwoStepLocked")     // too many wrong extra passwords; try again later
	ErrTwoStepSame       = errs.NewCodeError(20214, "TwoStepSame")       // the extra password is the same as the login password
	ErrLoginLocked       = errs.NewCodeError(20222, "LoginLocked")       // too many wrong passwords for this account or from this address; errDlt is only the seconds to wait, a bare number the app parses

	// End-to-end encryption.
	// 20218-20221 were 20208-20210 and 20214 before main took those codes; a code keeps its meaning once used.
	ErrDeviceRevoked    = errs.NewCodeError(20218, "DeviceRevoked")    // this encryption device was revoked or expired
	ErrDeviceLimit      = errs.NewCodeError(20219, "DeviceLimit")      // the account already has the maximum number of active devices
	ErrKeyVersionStale  = errs.NewCodeError(20220, "KeyVersionStale")  // the account keys rotated; sync this device's keys first
	ErrGroupDismissed   = errs.NewCodeError(20221, "GroupDismissed")   // the group was dismissed
	ErrGroupKeyConflict = errs.NewCodeError(20215, "GroupKeyConflict") // another device already made this group-key version; use it
	ErrGroupKeyMembers  = errs.NewCodeError(20216, "GroupKeyMembers")  // the copies do not match the members now; refresh and retry
	ErrGroupTooLarge    = errs.NewCodeError(20217, "GroupTooLarge")    // the group has more members than encrypted chats support

	// The sign-in waits for approval by another device of the account: until then its token
	// reaches only the approval routes, and every other route answers this code.
	ErrSignInPendingApproval = errs.NewCodeError(20223, "SignInPendingApproval")
)
