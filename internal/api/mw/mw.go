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

package mw

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/chat/pkg/protocol/admin"
	constantpb "github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
)

func New(client admin.AdminClient) *MW {
	return &MW{client: client}
}

type MW struct {
	client admin.AdminClient
}

func (o *MW) parseToken(c *gin.Context) (string, int32, string, error) {
	token := c.GetHeader("token")
	if token == "" {
		return "", 0, "", errs.ErrArgs.WrapMsg("token is empty")
	}
	resp, err := o.client.ParseToken(c, &admin.ParseTokenReq{Token: token})
	if err != nil {
		return "", 0, "", err
	}
	return resp.UserID, resp.UserType, token, nil
}

// checkTokenState checks the token's state. A pending sign-in (constant.PendingChatToken) is
// taken only where allowPending is true: the routes that approve it.
func (o *MW) checkTokenState(c *gin.Context, userID string, token string, allowPending bool) error {
	resp, err := o.client.GetUserToken(c, &admin.GetUserTokenReq{UserID: userID})
	if err != nil {
		return err
	}
	if len(resp.TokensMap) == 0 {
		return errs.ErrTokenExpired.Wrap()
	}
	if v, ok := resp.TokensMap[token]; ok {
		switch v {
		case constantpb.NormalToken:
		case constantpb.KickedToken:
			return errs.ErrTokenExpired.Wrap()
		case constant.PendingChatToken:
			if !allowPending {
				return eerrs.ErrSignInPendingApproval.WrapMsg("sign-in waits for approval by another device")
			}
		default:
			return errs.ErrTokenUnknown.Wrap()
		}
	} else {
		return errs.ErrTokenExpired.Wrap()
	}
	return nil
}

func (o *MW) setToken(c *gin.Context, userID string, userType int32) {
	SetToken(c, userID, userType)
}

// anyUserType makes checkToken take a token of either user type.
const anyUserType int32 = 0

// checkToken lets the request on with the token's user set, or aborts it. The token must be of
// userType (anyUserType: either) and in a usable state; a sign-in still waiting for approval is
// taken only where allowPending is true.
func (o *MW) checkToken(c *gin.Context, userType int32, allowPending bool) {
	userID, tokenType, token, err := o.parseToken(c)
	if err == nil && userType != anyUserType && tokenType != userType {
		err = errs.ErrArgs.WrapMsg("token type error")
	}
	if err == nil {
		err = o.checkTokenState(c, userID, token, allowPending)
	}
	if err != nil {
		c.Abort()
		apiresp.GinError(c, err)
		return
	}
	o.setToken(c, userID, tokenType)
}

func (o *MW) CheckToken(c *gin.Context) {
	o.checkToken(c, anyUserType, false)
}

// CheckApprovalToken is CheckUser that also takes a sign-in still waiting for approval: for the
// routes such a sign-in needs to be approved (pairing, the recovery code, an account reset,
// registering the device, the approval itself) and nothing else.
func (o *MW) CheckApprovalToken(c *gin.Context) {
	o.checkToken(c, constant.NormalUser, true)
}

func (o *MW) CheckAdmin(c *gin.Context) {
	o.checkToken(c, constant.AdminUser, false)
}

func (o *MW) CheckUser(c *gin.Context) {
	o.checkToken(c, constant.NormalUser, false)
}

func (o *MW) CheckAdminOrNil(c *gin.Context) {
	defer c.Next()
	userID, userType, _, err := o.parseToken(c)
	if err != nil {
		return
	}
	if userType == constant.AdminUser {
		o.setToken(c, userID, constant.AdminUser)
	}
}

func SetToken(c *gin.Context, userID string, userType int32) {
	c.Set(constant.RpcOpUserID, userID)
	c.Set(constant.RpcOpUserType, []string{strconv.Itoa(int(userType))})
	c.Set(constant.RpcCustomHeader, []string{constant.RpcOpUserType})
}
