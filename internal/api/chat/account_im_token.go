package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/redis/go-redis/v9"
)

// Taking an IM token signs out the account's other device on the same platform
// (OpenIM multiLogin). A new device that needs another device to approve it for
// encryption therefore signs in with deferIM, gets only its chat token, and takes
// the IM token here once that device has approved it (or the user went on
// without). Only that sign-in can: the login leaves a grant bound to its chat
// token and platform for a while, and taking the token uses it up. A chat token
// alone never mints IM tokens, so a ban or IP rule checked at login still holds.

const imTokenGrantLifetime = 30 * time.Minute

type imTokenGrantStore interface {
	put(ctx context.Context, key, chatToken string) error
	matches(ctx context.Context, key, chatToken string) (bool, error)
	drop(ctx context.Context, key string) error
}

func imTokenGrantKey(userID string, platform int32) string {
	return "XIM_IM_TOKEN_GRANT:" + userID + ":" + strconv.Itoa(int(platform))
}

type redisIMTokenGrants struct{ rdb redis.UniversalClient }

func (g redisIMTokenGrants) put(ctx context.Context, key, chatToken string) error {
	return errs.Wrap(g.rdb.Set(ctx, key, chatToken, imTokenGrantLifetime).Err())
}

func (g redisIMTokenGrants) matches(ctx context.Context, key, chatToken string) (bool, error) {
	kept, err := g.rdb.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, errs.Wrap(err)
	}
	return chatToken != "" && kept == chatToken, nil
}

func (g redisIMTokenGrants) drop(ctx context.Context, key string) error {
	return errs.Wrap(g.rdb.Del(ctx, key).Err())
}

// grantIMToken lets the sign-in that deferred its IM token take it later.
func (o *Api) grantIMToken(ctx context.Context, userID string, platform int32, chatToken string) error {
	if o.imTokenGrants == nil {
		return errs.New("IM token grants unavailable")
	}
	return o.imTokenGrants.put(ctx, imTokenGrantKey(userID, platform), chatToken)
}

const loginBodyLimit = 64 << 10

// loginDefersIM reads deferIM from the login body and leaves the body for the
// request parser.
func loginDefersIM(c *gin.Context) (bool, error) {
	if c.Request.Body == nil {
		return false, nil
	}
	// Signed out, so capped like the other bodies read whole here.
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, loginBodyLimit))
	if err != nil {
		return false, errs.ErrArgs.WrapMsg("invalid or oversized login request body")
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	var options struct {
		DeferIM bool `json:"deferIM"`
	}
	_ = json.Unmarshal(body, &options)
	return options.DeferIM, nil
}

func (o *Api) IMToken(c *gin.Context) {
	var req struct {
		Platform int32 `json:"platform"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || constant.PlatformIDToName(int(req.Platform)) == "" {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("invalid platform"))
		return
	}
	userID, err := mctx.CheckUser(c)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if o.imTokenGrants == nil {
		apiresp.GinError(c, errs.New("IM token grants unavailable"))
		return
	}
	key := imTokenGrantKey(userID, req.Platform)
	granted, err := o.imTokenGrants.matches(c, key, c.GetHeader("token"))
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	if !granted {
		apiresp.GinError(c, errs.ErrNoPermission.WrapMsg("no deferred sign-in to finish"))
		return
	}
	imToken, err := o.userIMToken(c, userID, req.Platform)
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	// Used up once the token is out; a failed request above can be tried again.
	if err := o.imTokenGrants.drop(c, key); err != nil {
		log.ZWarn(c, "im token grant: not dropped", err, "userID", userID)
	}
	apiresp.GinSuccess(c, gin.H{"imToken": imToken})
}

// userIMToken issues the user's OpenIM token for one platform, which signs out
// that platform's other session (multiLogin).
func (o *Api) userIMToken(c *gin.Context, userID string, platform int32) (string, error) {
	adminToken, err := o.imApiCaller.ImAdminTokenWithDefaultAdmin(c)
	if err != nil {
		return "", err
	}
	return o.imApiCaller.GetUserToken(mctx.WithApiToken(c, adminToken), userID, platform)
}
