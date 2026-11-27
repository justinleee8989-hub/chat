package chat

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/openimsdk/chat/pkg/appupdate"
	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/protocol/admin"
	"github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/tools/a2r"
	"github.com/openimsdk/tools/log"
)

// 热更新 and desktop updates, as the app sees them, without a token (it checks before anyone
// signs in): expo-updates' manifest and assets, launch reports, and the desktop app's feed and
// builds. Which entry a device gets is the admin RPC's; the files come from the update bucket.

// initAppUpdates opens the update bucket when app-update.yml enables app updates.
func (o *Api) initAppUpdates(ctx context.Context, cfg *config.AppUpdate) error {
	storage, err := appupdate.OpenStorage(ctx, cfg)
	if err != nil {
		return err
	}
	o.appUpdates = storage
	return nil
}

// AppUpdateManifest answers expo-updates' update check: the signed manifest or directive the
// device gets, or 204 when there is none.
func (o *Api) AppUpdateManifest(c *gin.Context) {
	req, bad := appupdate.ParseManifestRequest(c.Request.Header)
	if bad != "" {
		c.String(http.StatusBadRequest, bad)
		return
	}
	appupdate.ProtocolHeaders(c.Writer.Header())
	// expo-updates sends no operationID, and GinParseOperationID only reads it on POST; the RPC
	// call needs one.
	operationID := c.GetHeader(constant.OperationID)
	if operationID == "" {
		operationID = "app-update-" + uuid.NewString()
	}
	c.Set(constant.OperationID, operationID)
	resp, err := o.adminClient.PickAppUpdate(c, &admin.PickAppUpdateReq{
		Channel: req.Channel, Platform: req.Platform, RuntimeVersion: req.RuntimeVersion, DeviceID: req.DeviceID,
	})
	if err != nil {
		log.ZError(c, "app update: pick", err)
		c.String(http.StatusInternalServerError, "try again later")
		return
	}
	if resp.Update == nil {
		c.Status(http.StatusNoContent)
		return
	}
	contentType, body, err := appupdate.Response(resp.Update.Kind, resp.Update.Body, resp.Update.Signature)
	if err != nil {
		c.String(http.StatusInternalServerError, "try again later")
		return
	}
	// The CORS middleware has already set a JSON Content-Type, which c.Data would keep.
	c.Header("Content-Type", contentType)
	c.Data(http.StatusOK, contentType, body)
}

// AppUpdateAsset streams one stored asset. Its name is its hash, so it never changes and caches
// forever.
func (o *Api) AppUpdateAsset(c *gin.Context) {
	key := c.Param("key")
	if o.appUpdates == nil || !appupdate.ValidAssetKey(key) {
		c.Status(http.StatusNotFound)
		return
	}
	blob, err := o.appUpdates.Get(c, key)
	if errors.Is(err, appupdate.ErrNotFound) {
		c.Status(http.StatusNotFound)
		return
	}
	if err != nil {
		log.ZError(c, "app update: read asset", err, "key", key)
		c.Status(http.StatusInternalServerError)
		return
	}
	defer blob.Close()
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Header("Content-Type", blob.ContentType)
	c.DataFromReader(http.StatusOK, blob.Size, blob.ContentType, blob, nil)
}

// ReportAppUpdateLaunch counts whether an update came up on a device.
func (o *Api) ReportAppUpdateLaunch(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.ReportAppUpdateLaunch, o.adminClient)
}

// DesktopUpdateFile serves a desktop release file, with ranges (electron-updater resumes and
// downloads differences by range). The feed files must always be read fresh.
func (o *Api) DesktopUpdateFile(c *gin.Context) {
	channel, file := c.Param("channel"), c.Param("file")
	if o.appUpdates == nil || !appupdate.ValidChannel(channel) || !appupdate.ValidDesktopFile(file) {
		c.Status(http.StatusNotFound)
		return
	}
	obj, info, err := o.appUpdates.GetDesktop(c, channel, file)
	if errors.Is(err, appupdate.ErrNotFound) {
		c.Status(http.StatusNotFound)
		return
	}
	if err != nil {
		log.ZError(c, "app update: read desktop file", err, "channel", channel, "file", file)
		c.Status(http.StatusInternalServerError)
		return
	}
	defer obj.Close()
	if appupdate.DesktopFeedFile(file) {
		c.Header("Cache-Control", "no-cache")
	} else {
		c.Header("Cache-Control", "public, max-age=86400")
	}
	contentType := info.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	c.Header("Content-Type", contentType)
	http.ServeContent(c.Writer, c.Request, file, info.LastModified, obj)
}
