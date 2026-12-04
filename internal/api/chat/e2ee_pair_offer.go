package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/redis/go-redis/v9"
)

// When a new device asks to sign in, the trusted device shows who is asking: the
// model and system the new device says it is, and the address the request came
// from as the server saw it. The pairing offer itself is a proto message relayed
// as is, so this rides beside it: the API layer reads the optional "device"
// field from the offer's body, files it with the address under the offer's
// session for a few minutes, and the trusted device fetches it when the offer
// arrives. The model is only what the new device claims; the address and place
// are the server's own.
const (
	pairOfferLifetime  = 10 * time.Minute
	pairOfferTextLimit = 40
)

type pairOfferStore interface {
	save(ctx context.Context, key string, info []byte) error
	load(ctx context.Context, key string) ([]byte, error)
}

func pairOfferKey(userID, sessionID string) string {
	return "XIM_E2EE_PAIR_OFFER:" + userID + ":" + sessionID
}

type redisPairOffers struct{ rdb redis.UniversalClient }

func (s redisPairOffers) save(ctx context.Context, key string, info []byte) error {
	return errs.Wrap(s.rdb.Set(ctx, key, info, pairOfferLifetime).Err())
}

func (s redisPairOffers) load(ctx context.Context, key string) ([]byte, error) {
	info, err := s.rdb.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return nil, nil
	}
	return info, errs.Wrap(err)
}

// pairOfferInfo is what the trusted device is shown.
type pairOfferInfo struct {
	DeviceID string `json:"deviceID"`
	Model    string `json:"model,omitempty"`
	OS       string `json:"os,omitempty"`
	IP       string `json:"ip,omitempty"`
	Location string `json:"location,omitempty"`
}

// offerDevice is the part of the offer body the proto message does not carry.
type offerDevice struct {
	Device struct {
		Model string `json:"model"`
		OS    string `json:"os"`
	} `json:"device"`
}

// peekBody reads the request body and puts it back for the parser. The e2ee
// routes have already read it into memory under their size limit
// (limitE2EERequestBody), so this only copies what is there.
func peekBody(c *gin.Context) []byte {
	if c.Request.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	return raw
}

// deviceText keeps a short single line of printable text: it is shown as is.
func deviceText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > pairOfferTextLimit {
		s = strings.TrimSpace(string(runes[:pairOfferTextLimit]))
	}
	return s
}

// plainIP writes an address the usual way (an IPv4-mapped IPv6 address as IPv4), or "" if it is not one.
func plainIP(ip string) string {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return ""
	}
	return parsed.String()
}

// requestPlace is the address an offer came from, as the server saw it, and where that is.
func (o *Api) requestPlace(c *gin.Context) (ip, location string) {
	raw, err := o.GetClientIP(c)
	if err != nil {
		return "", ""
	}
	if ip = plainIP(raw); ip == "" || o.places == nil {
		return ip, ""
	}
	return ip, deviceText(o.places.locate(ip))
}

// keepPairOffer files who sent an offer about to be relayed. Like the inbox, a
// failure only logs: the offer still goes out, and the trusted device then shows
// the request without these details. An offer that then fails to go out leaves
// this behind for its lifetime, where no trusted device asks for it.
func (o *Api) keepPairOffer(ctx context.Context, req *chatpb.E2EEDevicePairSignalReq, body []byte, ip, location string) {
	userID, err := mctx.CheckUser(ctx)
	if err != nil {
		return
	}
	var extra offerDevice
	_ = json.Unmarshal(body, &extra)
	info := pairOfferInfo{
		DeviceID: req.DeviceID,
		Model:    deviceText(extra.Device.Model),
		OS:       deviceText(extra.Device.OS),
		IP:       ip,
		Location: location,
	}
	raw, err := json.Marshal(info)
	if err == nil {
		err = o.pairOffers.save(ctx, pairOfferKey(userID, req.SessionID), raw)
	}
	if err != nil {
		log.ZWarn(ctx, "pairing offer: not kept", err)
	}
}

// E2EEDevicePairOffer hands a device of the same account who sent an offer.
// An offer that was never filed, or has expired, answers with no info.
func (o *Api) E2EEDevicePairOffer(c *gin.Context) {
	var req struct {
		SessionID string `json:"sessionID"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !chatpb.ValidPairSessionID(req.SessionID) {
		apiresp.GinError(c, eerrs.RedactE2EEError(errs.ErrArgs.WrapMsg("invalid session")))
		return
	}
	userID, err := mctx.CheckUser(c)
	if err != nil {
		apiresp.GinError(c, eerrs.RedactE2EEError(err))
		return
	}
	var info *pairOfferInfo
	if o.pairOffers != nil {
		raw, err := o.pairOffers.load(c, pairOfferKey(userID, req.SessionID))
		if err != nil {
			apiresp.GinError(c, eerrs.RedactE2EEError(err))
			return
		}
		if raw != nil {
			info = &pairOfferInfo{}
			if json.Unmarshal(raw, info) != nil {
				info = nil
			}
		}
	}
	apiresp.GinSuccess(c, gin.H{"offer": info})
}
