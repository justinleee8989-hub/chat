package chat

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/redis/go-redis/v9"
)

// A device that has signed in but waits for another device's approval before it
// takes its IM token (account_im_token.go) is not on OpenIM, so the online notices
// that carry pairing replies never reach it. What is addressed to one device (a
// nonce, a reveal, an approval) is therefore also kept here, as the notice carried
// it, for a few minutes, until that device collects it. The approval is sealed to
// the new device's pairing key and the nonce is public, so this keeps nothing the
// relay did not already see.
const (
	pairSignalOffer = "offer"
	pairSignalNonce = "nonce"
	pairSignalClose = "close"
)

const (
	pairInboxLifetime = 10 * time.Minute
	pairInboxLimit    = 16
)

type pairInboxStore interface {
	put(ctx context.Context, key string, notice []byte) error
	take(ctx context.Context, key string) ([]string, error)
}

func pairInboxKey(userID, deviceID string) string {
	return "XIM_E2EE_PAIR_INBOX:" + userID + ":" + deviceID
}

type redisPairInbox struct{ rdb redis.UniversalClient }

func (b redisPairInbox) put(ctx context.Context, key string, notice []byte) error {
	pipe := b.rdb.TxPipeline()
	pipe.RPush(ctx, key, notice)
	pipe.LTrim(ctx, key, -pairInboxLimit, -1)
	pipe.PExpire(ctx, key, pairInboxLifetime)
	_, err := pipe.Exec(ctx)
	return errs.Wrap(err)
}

func (b redisPairInbox) take(ctx context.Context, key string) ([]string, error) {
	pipe := b.rdb.TxPipeline()
	read := pipe.LRange(ctx, key, 0, -1)
	pipe.Del(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, errs.Wrap(err)
	}
	return read.Val(), nil
}

type pairNotice struct {
	Key  string `json:"key"`
	Data string `json:"data"`
}

// keepPairNotice files what was just relayed for the one device it is addressed to.
// The relay has already gone out to the online devices, so a failure here only
// logs: answering it as an error would have the sender retry what was delivered.
// A device not on OpenIM that misses it sees nothing arrive and can refresh.
func (o *Api) keepPairNotice(ctx context.Context, deviceID, key string, data func(userID string) ([]byte, error)) {
	if deviceID == "" {
		return
	}
	if err := o.putPairNotice(ctx, deviceID, key, data); err != nil {
		log.ZWarn(ctx, "pairing inbox: not kept", err, "key", key)
	}
}

func (o *Api) putPairNotice(ctx context.Context, deviceID, key string, data func(userID string) ([]byte, error)) error {
	if o.pairInbox == nil {
		return errs.New("pairing inbox unavailable")
	}
	userID, err := mctx.CheckUser(ctx)
	if err != nil {
		return err
	}
	payload, err := data(userID)
	if err != nil {
		return errs.Wrap(err)
	}
	notice, err := json.Marshal(pairNotice{Key: key, Data: string(payload)})
	if err != nil {
		return errs.Wrap(err)
	}
	return o.pairInbox.put(ctx, pairInboxKey(userID, deviceID), notice)
}

func (o *Api) E2EEDevicePair(c *gin.Context) {
	e2eeCallThen(c, chatpb.ChatClient.E2EEDevicePair, o.chatClient, func(ctx context.Context, req *chatpb.E2EEDevicePairReq) {
		o.keepPairNotice(ctx, req.RecipientDeviceID, chatpb.E2EEPairNoticeKey, req.NoticeData)
	})
}

func (o *Api) E2EEDevicePairSignal(c *gin.Context) {
	body := peekBody(c)
	// Who sent an offer is filed before the offer goes out: a trusted device asks
	// for it as soon as the offer arrives.
	fileOffer := func(ctx context.Context, req *chatpb.E2EEDevicePairSignalReq) {
		if req.Kind == pairSignalOffer && o.pairOffers != nil {
			ip, location := o.requestPlace(c)
			o.keepPairOffer(ctx, req, body, ip, location)
		}
	}
	e2eeCallAround(c, chatpb.ChatClient.E2EEDevicePairSignal, o.chatClient, fileOffer, func(ctx context.Context, req *chatpb.E2EEDevicePairSignalReq) {
		// Only the nonce and the close go to the waiting device; the reveal goes back
		// to a device already on OpenIM, which never collects an inbox.
		if req.Kind == pairSignalNonce || req.Kind == pairSignalClose {
			o.keepPairNotice(ctx, req.ToDeviceID, chatpb.E2EEPairSignalNoticeKey, req.NoticeData)
		}
	})
}

// E2EEDevicePairInbox hands the caller's device what was kept for it, once.
func (o *Api) E2EEDevicePairInbox(c *gin.Context) {
	var req struct {
		DeviceID string `json:"deviceID"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !chatpb.ValidE2EEID(req.DeviceID) {
		apiresp.GinError(c, eerrs.RedactE2EEError(errs.ErrArgs.WrapMsg("invalid device")))
		return
	}
	userID, err := mctx.CheckUser(c)
	if err != nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(err))
		return
	}
	if o.pairInbox == nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(errs.New("pairing inbox unavailable")))
		return
	}
	kept, err := o.pairInbox.take(c, pairInboxKey(userID, req.DeviceID))
	if err != nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(err))
		return
	}
	notices := make([]pairNotice, 0, len(kept))
	for _, raw := range kept {
		var notice pairNotice
		if json.Unmarshal([]byte(raw), &notice) == nil {
			notices = append(notices, notice)
		}
	}
	apiresp.GinSuccess(c, gin.H{"notices": notices})
}
