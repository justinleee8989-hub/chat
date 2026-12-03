package chat

import (
	"github.com/gin-gonic/gin"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
)

// Do not pass panic values or request headers to Gin's generic recovery logger.
func recoverE2EERequest(c *gin.Context) {
	defer func() {
		if recover() != nil {
			err := errs.ErrInternalServer.WrapMsg("E2EE request failed")
			log.ZError(c.Request.Context(), "E2EE handler panic", err)
			c.Abort()
			if !c.Writer.Written() {
				apiresp.GinError(c, err)
			}
		}
	}()
	c.Next()
}
