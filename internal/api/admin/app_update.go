package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/openimsdk/chat/pkg/appupdate"
	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/chat/pkg/protocol/admin"
	"github.com/openimsdk/tools/a2r"
	"github.com/openimsdk/tools/apiresp"
	"github.com/openimsdk/tools/errs"
)

// 热更新 and desktop updates, for the release script (admins only). Entries go through the admin
// RPC; uploaded files go straight to the update bucket, which RPC is not made for.

// initAppUpdates opens the update bucket when app-update.yml enables app updates.
func (o *Api) initAppUpdates(ctx context.Context, cfg *config.AppUpdate) error {
	storage, err := appupdate.OpenStorage(ctx, cfg)
	if err != nil {
		return err
	}
	o.appUpdates = storage
	return nil
}

func (o *Api) appUpdatesOff(c *gin.Context) bool {
	if o.appUpdates == nil {
		apiresp.GinError(c, eerrs.ErrFeatureDisabled.WrapMsg("app updates are not enabled on this server"))
		return true
	}
	return false
}

type appUpdateAssetResp struct {
	Key  string `json:"key"`
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

// UploadAppUpdateAsset stores one file (form field "file", with "contentType") under its SHA-256.
func (o *Api) UploadAppUpdateAsset(c *gin.Context) {
	if o.appUpdatesOff(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, appupdate.MaxAssetBytes+1<<20)
	file, _, err := c.Request.FormFile("file")
	if err != nil {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("form field file is required"))
		return
	}
	defer file.Close()
	contentType := c.Request.FormValue("contentType")
	if contentType == "" {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("form field contentType is required"))
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, appupdate.MaxAssetBytes+1))
	if err != nil {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("could not read the file"))
		return
	}
	if len(data) > appupdate.MaxAssetBytes {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("asset is larger than "+strconv.Itoa(appupdate.MaxAssetBytes>>20)+" MB"))
		return
	}
	sum := sha256.Sum256(data)
	key := hex.EncodeToString(sum[:])
	if want := c.Request.FormValue("sha256"); want != "" && want != key {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("uploaded content does not match sha256"))
		return
	}
	has, err := o.appUpdates.Has(c, key)
	if err == nil && !has {
		err = o.appUpdates.Put(c, key, contentType, bytes.NewReader(data), int64(len(data)))
	}
	if err != nil {
		apiresp.GinError(c, err)
		return
	}
	hash, _ := appupdate.HashOfKey(key)
	apiresp.GinSuccess(c, appUpdateAssetResp{Key: key, Hash: hash, Size: int64(len(data))})
}

// UploadDesktopUpdateFile stores one desktop release file (form fields channel, name, file).
// The release script uploads the build first and the feed last, so the feed never names a file
// that is not there yet.
func (o *Api) UploadDesktopUpdateFile(c *gin.Context) {
	if o.appUpdatesOff(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, appupdate.MaxDesktopBytes+1<<20)
	channel, name := c.Request.FormValue("channel"), c.Request.FormValue("name")
	if !appupdate.ValidChannel(channel) || !appupdate.ValidDesktopFile(name) {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("channel and name (one file name) are required"))
		return
	}
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("form field file is required"))
		return
	}
	defer file.Close()
	if header.Size > appupdate.MaxDesktopBytes {
		apiresp.GinError(c, errs.ErrArgs.WrapMsg("file is larger than 1 GB"))
		return
	}
	if err := o.appUpdates.PutDesktop(c, channel, name, appupdate.DesktopContentType(name), file, header.Size); err != nil {
		apiresp.GinError(c, err)
		return
	}
	apiresp.GinSuccess(c, gin.H{"channel": channel, "name": name, "size": header.Size})
}

func (o *Api) RegisterAppUpdate(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.RegisterAppUpdate, o.adminClient)
}

func (o *Api) GetAppUpdate(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.GetAppUpdate, o.adminClient)
}

func (o *Api) SearchAppUpdate(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.SearchAppUpdate, o.adminClient)
}

func (o *Api) SetAppUpdateStatus(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.SetAppUpdateStatus, o.adminClient)
}

func (o *Api) SetAppUpdateRollout(c *gin.Context) {
	a2r.Call(c, admin.AdminClient.SetAppUpdateRollout, o.adminClient)
}
