package chat

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
)

// voipTokenLifetime is how long, in seconds, the IM server keeps a VoIP token, as the app's
// PUSH_TOKEN_LIFETIME for its notification token: the app gives it again on every connection, so
// only an iPhone that stopped opening the app runs out.
const voipTokenLifetime = 30 * 24 * 60 * 60

// imVoIPTokenReq is the IM server's request to keep a user's PushKit (VoIP) token, where its APNs
// channel sends a call's pushes as VoIP pushes the app reports to CallKit (open-im-server
// internal/api/voiptoken, which checks the token). Admin only; an empty token removes it.
type imVoIPTokenReq struct {
	UserID     string `json:"userID"`
	Token      string `json:"token"`
	ExpireTime int64  `json:"expireTime"`
}

var imSetVoIPToken = imapi.NewApiCaller[imVoIPTokenReq, struct{}]("/third/voip_token")

// RTCVoIPToken keeps the signed-in user's PushKit token (or, empty, removes it): an iPhone that
// shows calls in the system's call banner gives it on every connection, and an empty one when it
// signs out or cannot use the banner (before iOS 17.4).
func (o *Api) RTCVoIPToken(c *gin.Context) {
	user, err := mctx.CheckUser(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if o.rtcAuthority == nil {
		apiresp.GinError(c, eerrs.ErrFeatureDisabled.WrapMsg("call service disabled"))
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, rtcMaxBodyBytes)
	var req struct {
		Token string `json:"token"`
	}
	if err = c.ShouldBindJSON(&req); err != nil {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("invalid voip token"))
		return
	}
	ctx := rtcOperationContext(c)
	token, err := o.imApiCaller.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if _, err = imSetVoIPToken.Call(mctx.WithApiToken(ctx, token), o.imURL,
		&imVoIPTokenReq{UserID: user, Token: req.Token, ExpireTime: voipTokenLifetime}); err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, nil)
}
