package admin

import (
	"context"
	"time"

	"github.com/openimsdk/chat/pkg/appupdate"
	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/eerrs"
	"github.com/openimsdk/chat/pkg/protocol/admin"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/openimsdk/tools/utils/datautil"
	"go.mongodb.org/mongo-driver/mongo"
)

// appUpdates is what 热更新 needs besides the database; storage nil means app updates are off.
type appUpdates struct {
	storage  *appupdate.Blobs
	verifier *appupdate.Verifier
}

func (o *adminServer) appUpdatesOff() error {
	if o.AppUpdates.storage == nil {
		return eerrs.ErrFeatureDisabled.WrapMsg("app updates are not enabled on this server")
	}
	return nil
}

func db2pbAppUpdate(u *admindb.AppUpdate) *admin.AppUpdate {
	millis := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.UnixMilli()
	}
	return &admin.AppUpdate{
		Id:             u.ID,
		Kind:           u.Kind,
		Channel:        u.Channel,
		Platform:       u.Platform,
		RuntimeVersion: u.RuntimeVersion,
		Status:         u.Status,
		RolloutPercent: u.RolloutPercent,
		CommitTime:     millis(u.CommitTime),
		Body:           u.Body,
		Signature:      u.Signature,
		AssetKeys:      u.AssetKeys,
		Message:        u.Message,
		LaunchSuccess:  u.LaunchSuccess,
		LaunchFailure:  u.LaunchFailure,
		CreatedBy:      u.CreatedBy,
		CreateTime:     millis(u.CreateTime),
		UpdateTime:     millis(u.UpdateTime),
		PublishTime:    millis(u.PublishTime),
	}
}

// checkAssets says whether every asset is in storage, so devices find them when they come.
func (o *adminServer) checkAssets(ctx context.Context, keys []string) error {
	for _, key := range keys {
		has, err := o.AppUpdates.storage.Has(ctx, key)
		if err != nil {
			return err
		}
		if !has {
			return errs.ErrArgs.WrapMsg("asset " + key + " is not uploaded")
		}
	}
	return nil
}

func (o *adminServer) takeAppUpdate(ctx context.Context, id string) (*admindb.AppUpdate, error) {
	u, err := o.Database.TakeAppUpdate(ctx, id)
	if IsNotFound(err) {
		return nil, errs.ErrRecordNotFound.WrapMsg("no update with this id")
	}
	return u, err
}

// RegisterAppUpdate records a signed manifest or directive as a draft.
func (o *adminServer) RegisterAppUpdate(ctx context.Context, req *admin.RegisterAppUpdateReq) (*admin.RegisterAppUpdateResp, error) {
	opUserID, err := mctx.CheckAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.appUpdatesOff(); err != nil {
		return nil, err
	}
	channel := req.Channel
	if channel == "" {
		channel = appupdate.DefaultChannel
	}
	rollout := int32(100)
	if req.RolloutPercent != nil {
		rollout = req.RolloutPercent.Value
	}
	checked, err := appupdate.CheckBody(req.Kind, req.Id, req.RuntimeVersion, req.Body)
	if err != nil {
		return nil, errs.ErrArgs.WrapMsg(err.Error())
	}
	if _, _, err := appupdate.ParseSignature(req.Signature); err != nil {
		return nil, errs.ErrArgs.WrapMsg(err.Error())
	}
	if v := o.AppUpdates.verifier; v != nil {
		if err := v.Verify(req.Body, req.Signature); err != nil {
			return nil, errs.ErrArgs.WrapMsg(err.Error())
		}
	}
	if err := o.checkAssets(ctx, checked.AssetKeys); err != nil {
		return nil, err
	}
	now := time.Now()
	u := &admindb.AppUpdate{
		ID: req.Id, Kind: req.Kind, Channel: channel, Platform: req.Platform, RuntimeVersion: req.RuntimeVersion,
		Status: admindb.AppUpdateStatusDraft, RolloutPercent: rollout, CommitTime: checked.CommitTime,
		Body: req.Body, Signature: req.Signature, AssetKeys: checked.AssetKeys, Message: req.Message,
		CreatedBy: opUserID, CreateTime: now, UpdateTime: now,
	}
	if err := o.Database.CreateAppUpdate(ctx, u); err != nil {
		if mongo.IsDuplicateKeyError(errs.Unwrap(err)) {
			return nil, errs.ErrDuplicateKey.WrapMsg("an update with this id is already registered")
		}
		return nil, err
	}
	u.Body, u.Signature = "", ""
	return &admin.RegisterAppUpdateResp{Update: db2pbAppUpdate(u)}, nil
}

// GetAppUpdate is one entry with its signed body, for re-publishing an old update under a new ID.
func (o *adminServer) GetAppUpdate(ctx context.Context, req *admin.GetAppUpdateReq) (*admin.GetAppUpdateResp, error) {
	if _, err := mctx.CheckAdmin(ctx); err != nil {
		return nil, err
	}
	if err := o.appUpdatesOff(); err != nil {
		return nil, err
	}
	u, err := o.takeAppUpdate(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return &admin.GetAppUpdateResp{Update: db2pbAppUpdate(u)}, nil
}

func (o *adminServer) SearchAppUpdate(ctx context.Context, req *admin.SearchAppUpdateReq) (*admin.SearchAppUpdateResp, error) {
	if _, err := mctx.CheckAdmin(ctx); err != nil {
		return nil, err
	}
	if err := o.appUpdatesOff(); err != nil {
		return nil, err
	}
	filter := admindb.AppUpdateFilter{Channel: req.Channel, Platform: req.Platform, RuntimeVersion: req.RuntimeVersion, Status: req.Status}
	total, list, err := o.Database.SearchAppUpdate(ctx, filter, req.Pagination)
	if err != nil {
		return nil, err
	}
	return &admin.SearchAppUpdateResp{Total: total, Updates: datautil.Slice(list, db2pbAppUpdate)}, nil
}

// SetAppUpdateStatus publishes, pauses or returns an entry to draft.
func (o *adminServer) SetAppUpdateStatus(ctx context.Context, req *admin.SetAppUpdateStatusReq) (*admin.SetAppUpdateStatusResp, error) {
	opUserID, err := mctx.CheckAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.appUpdatesOff(); err != nil {
		return nil, err
	}
	u, err := o.takeAppUpdate(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	update := map[string]any{"status": req.Status}
	if req.Status == admindb.AppUpdateStatusPublished {
		// The assets must still be there when devices come for them.
		if err := o.checkAssets(ctx, u.AssetKeys); err != nil {
			return nil, err
		}
		update["publish_time"] = time.Now()
	}
	if err := o.Database.UpdateAppUpdate(ctx, req.Id, update); err != nil {
		return nil, err
	}
	log.ZInfo(ctx, "app update status", "id", req.Id, "status", req.Status, "by", opUserID)
	return &admin.SetAppUpdateStatusResp{}, nil
}

// SetAppUpdateRollout changes the share of devices an entry reaches.
func (o *adminServer) SetAppUpdateRollout(ctx context.Context, req *admin.SetAppUpdateRolloutReq) (*admin.SetAppUpdateRolloutResp, error) {
	opUserID, err := mctx.CheckAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.appUpdatesOff(); err != nil {
		return nil, err
	}
	if err := o.Database.UpdateAppUpdate(ctx, req.Id, map[string]any{"rollout_percent": req.Percent.Value}); err != nil {
		if IsNotFound(err) {
			return nil, errs.ErrRecordNotFound.WrapMsg("no update with this id")
		}
		return nil, err
	}
	log.ZInfo(ctx, "app update rollout", "id", req.Id, "percent", req.Percent.Value, "by", opUserID)
	return &admin.SetAppUpdateRolloutResp{}, nil
}

// PickAppUpdate is the entry a device gets at its update check, with its signed body; none when
// there is nothing to hand out (or app updates are off). Anyone may ask: the app checks before
// anyone signs in.
func (o *adminServer) PickAppUpdate(ctx context.Context, req *admin.PickAppUpdateReq) (*admin.PickAppUpdateResp, error) {
	if o.AppUpdates.storage == nil {
		return &admin.PickAppUpdateResp{}, nil
	}
	list, err := o.Database.PublishedAppUpdates(ctx, req.Channel, req.Platform, req.RuntimeVersion, appupdate.Candidates)
	if err != nil {
		return nil, err
	}
	picked := appupdate.Pick(list, req.DeviceID)
	if picked == nil {
		return &admin.PickAppUpdateResp{}, nil
	}
	u, err := o.Database.TakeAppUpdate(ctx, picked.ID)
	if err != nil {
		return nil, err
	}
	// Paused or changed since it was picked: the device asks again later and gets what is
	// published then.
	if u.Status != admindb.AppUpdateStatusPublished || !appupdate.Reaches(u, req.DeviceID) {
		return nil, errs.ErrInternalServer.WrapMsg("app update changed while it was picked")
	}
	return &admin.PickAppUpdateResp{Update: db2pbAppUpdate(u)}, nil
}

// ReportAppUpdateLaunch counts whether an update came up on a device. Anyone may report; a
// device counts once per update and outcome, and reports for unknown updates are dropped.
func (o *adminServer) ReportAppUpdateLaunch(ctx context.Context, req *admin.ReportAppUpdateLaunchReq) (*admin.ReportAppUpdateLaunchResp, error) {
	if o.AppUpdates.storage == nil {
		return &admin.ReportAppUpdateLaunchResp{}, nil
	}
	if _, err := o.Database.ReportAppUpdateLaunch(ctx, req.UpdateId, req.DeviceId, req.Status); err != nil {
		return nil, err
	}
	return &admin.ReportAppUpdateLaunchResp{}, nil
}
