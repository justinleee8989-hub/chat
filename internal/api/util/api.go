package util

import (
	"context"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/tools/errs"
	"net"
	"strings"
)

type Api struct {
	ImUserID        string
	ProxyHeader     string
	ChatAdminUserID string
}

func (o *Api) WithAdminUser(ctx context.Context) context.Context {
	return mctx.WithAdminUser(ctx, o.ChatAdminUserID)
}

// GetClientIP is the address the request came from. Behind a proxy it is read
// from ProxyHeader, which the proxy must set itself: either overwritten with the
// peer it saw (X-Real-IP $remote_addr) or appended to (X-Forwarded-For
// $proxy_add_x_forwarded_for). In a list, only the last entry is the proxy's
// own; anything before it came from the client and can say anything.
func (o *Api) GetClientIP(c *gin.Context) (string, error) {
	if o.ProxyHeader == "" {
		ip, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		return ip, err
	}
	values := c.Request.Header.Values(o.ProxyHeader)
	if len(values) == 0 {
		return "", errs.ErrInternalServer.WrapMsg("proxy ip header " + o.ProxyHeader + " missing")
	}
	entries := strings.Split(values[len(values)-1], ",")
	ip := strings.TrimSpace(entries[len(entries)-1])
	if net.ParseIP(ip) == nil {
		return "", errs.ErrInternalServer.WrapMsg(fmt.Sprintf("parse proxy ip header %s failed: %q", o.ProxyHeader, ip))
	}
	return ip, nil
}

func (o *Api) GetDefaultIMAdminUserID() string {
	return o.ImUserID
}
