package chat

import (
	"bytes"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
)

func limitE2EERequestBody(c *gin.Context) {
	limit := int64(chatpb.E2EEMaxRequestBody)
	if c.FullPath() == "/e2ee/report/submit" {
		// One base64 envelope of up to E2EEMaxReportEnvelope bytes plus the request fields.
		limit = 3 << 20
	}
	// Enforce the route limit while reading, including chunked requests. A later
	// handler cannot raise a smaller reader's cap after that reader rejected it.
	body := http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	defer body.Close()
	raw, err := io.ReadAll(body)
	if err != nil {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("invalid or oversized E2EE request body"))
		c.Abort()
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	c.Next()
}
