package chat

import (
	"context"
	"encoding/json"
	"time"

	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/log"
)

// notifyDevicesChanged tells the account's own clients that its device list changed: a revoked
// device signs out, the others re-read the list. Best effort and off the request path; clients also
// check their device when they reconnect.
func (im e2eeOpenIM) notifyDevicesChanged(ctx context.Context, userID string) {
	go func() {
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := im.sendHint(bounded, userID, "xim.e2ee.devices", map[string]string{"userID": userID}); err != nil {
			log.ZWarn(bounded, "E2EE device notice failed", eerrs.RedactE2EEError(err), "userID", userID)
		}
	}()
}

// signOut ends every OpenIM session of the user, on all platforms.
func (im e2eeOpenIM) signOut(ctx context.Context, userID string) error {
	token, err := im.api.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return err
	}
	return im.api.ForceOffLine(mctx.WithApiToken(ctx, token), userID)
}

// sendHint sends one user's clients a reliable notice that carries no keys, only what to re-read.
func (im e2eeOpenIM) sendHint(ctx context.Context, userID, key string, payload any) error {
	ctx = imapi.WithRedactedLogs(ctx)
	token, err := im.api.ImAdminTokenWithDefaultAdmin(ctx)
	if err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = imapi.NewApiCaller[e2eeNotice, struct{}]("/msg/send_business_notification").Call(mctx.WithApiToken(ctx, token), im.url, &e2eeNotice{
		Key: key, Data: string(data), SendUserID: im.admin, RecvUserID: userID, ReliabilityLevel: constant.ReliableNotificationNoMsg,
	})
	return err
}
