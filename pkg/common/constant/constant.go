package constant

import "github.com/openimsdk/protocol/constant"

const (
	MountConfigFilePath = "CONFIG_PATH"
	KUBERNETES          = "kubernetes"
	ETCD                = "etcd"
)

const (
	// verificationCode used for.
	VerificationCodeForRegister      = 1 // Register
	VerificationCodeForResetPassword = 2 // Reset password
	VerificationCodeForLogin         = 3 // Login
	VerificationCodeForDeleteAccount = 4 // Delete the account (注销账号)
	VerificationCodeForTwoStep       = 5 // Turn on two-step verification, or reset it at sign-in
	// Replaces lost encryption keys (XIM E2EE account reset); only that operation accepts it.
	VerificationCodeForEncryptionReset = 6
)

const LogFileName = "chat.log"

// PendingChatToken is a chat token's state in CHAT_UID_TOKEN_STATUS while its sign-in waits for a
// registered device of the account to approve it (E2EESessionApprove). Only the approval routes
// take it; every other route accepts NormalToken (0) alone. Not one of OpenIM's token states.
const PendingChatToken = 100

// block unblock.
const (
	BlockUser   = 1
	UnblockUser = 2
)

// AccountType.
const (
	Email   = "email"
	Phone   = "phone"
	Account = "account"
)

// Mode.
const (
	UserMode  = "user"
	AdminMode = "admin"
)

const DefaultAdminLevel = 100

// user level.
const (
	NormalAdmin       = 80
	AdvancedUserLevel = 100
)

// AddFriendCtrl.
const (
	OrdinaryUserAddFriendEnable  = 1  // Allow ordinary users to add friends
	OrdinaryUserAddFriendDisable = -1 // Do not allow ordinary users to add friends
)

const (
	NormalUser = 1
	AdminUser  = 2
)

// mini-app
const (
	StatusOnShelf = 1 // OnShelf
	StatusUnShelf = 2 // UnShelf
)

const (
	LimitNil             = 0 // None
	LimitEmpty           = 1 // Neither are restricted
	LimitOnlyLoginIP     = 2 // Only login is restricted
	LimitOnlyRegisterIP  = 3 // Only registration is restricted
	LimitLoginIP         = 4 // Restrict login
	LimitRegisterIP      = 5 // Restrict registration
	LimitLoginRegisterIP = 6 // Restrict both login and registration
)

const (
	InvitationCodeAll    = 0 // All
	InvitationCodeUsed   = 1 // Used
	InvitationCodeUnused = 2 // Unused
)

const (
	RpcOpUserID   = constant.OpUserID
	RpcOpUserType = "opUserType"
)

const RpcCustomHeader = constant.RpcCustomHeader

const NeedInvitationCodeRegisterConfigKey = "needInvitationCodeRegister"

const (
	DefaultAllowVibration = 1
	DefaultAllowBeep      = 1
	DefaultAllowAddFriend = 1
)

// Who a privacy setting lets in: anyone, the user's friends, or no one. An account made
// before a setting existed has 0 there, which each setting reads as its own default
// (see BirthAudience, CallAudience and GroupInviteAudience).
const (
	AudienceUnset    = 0
	AudienceEveryone = 1
	AudienceFriends  = 2
	AudienceNobody   = 3
)

// BioMaxLength is the longest profile bio, in characters.
const BioMaxLength = 70

// BirthAudience is who may see the user's birthday; friends unless they chose otherwise.
func BirthAudience(v int32) int32 { return audienceOr(v, AudienceFriends) }

// CallAudience is who may start a one-to-one call with the user; friends unless they chose otherwise.
func CallAudience(v int32) int32 { return audienceOr(v, AudienceFriends) }

// GroupInviteAudience is who may add the user to a group; anyone unless they chose otherwise.
func GroupInviteAudience(v int32) int32 { return audienceOr(v, AudienceEveryone) }

// LastSeenAudience is who may see when the user was last online; friends unless they chose otherwise.
func LastSeenAudience(v int32) int32 { return audienceOr(v, AudienceFriends) }

// AutoDeleteTimes are the auto-delete times, in seconds, a conversation (or the default for new
// ones) may have: off, 1 day, 1 week, 1 month.
var AutoDeleteTimes = []int32{0, 86400, 7 * 86400, 30 * 86400}

// ValidAutoDelete says whether seconds is one of AutoDeleteTimes.
func ValidAutoDelete(seconds int32) bool {
	for _, v := range AutoDeleteTimes {
		if v == seconds {
			return true
		}
	}
	return false
}

func audienceOr(v, fallback int32) int32 {
	if v < AudienceEveryone || v > AudienceNobody {
		return fallback
	}
	return v
}

const (
	FinDAllUser    = 0
	FindNormalUser = 1
)

const CtxApiToken = "api-token"

const (
	AccountRegister = iota
	EmailRegister
	PhoneRegister
)

const (
	GenderFemale  = 0 // female
	GenderMale    = 1 // male
	GenderUnknown = 2 // unknown
)

// Credential Type
const (
	CredentialAccount = iota
	CredentialPhone
	CredentialEmail
)

// verifyCode use
const (
	VerifySuperCode = "supercode"
	VerifyALi       = "ali"
	VerifyMail      = "mail"
)
