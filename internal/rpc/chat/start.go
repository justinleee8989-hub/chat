package chat

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/mctx"
	"github.com/openimsdk/chat/pkg/common/rtc"
	"github.com/openimsdk/chat/pkg/protocol/admin"
	"github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/db/redisutil"
	"github.com/openimsdk/tools/discovery"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/log"
	"github.com/openimsdk/tools/mw"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/db/cache"
	"github.com/openimsdk/chat/pkg/common/db/database"
	chatmodel "github.com/openimsdk/chat/pkg/common/db/model/chat"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/email"
	chatClient "github.com/openimsdk/chat/pkg/rpclient/chat"
	"github.com/openimsdk/chat/pkg/sms"
)

type Config struct {
	RpcConfig     config.Chat
	RedisConfig   config.Redis
	MongodbConfig config.Mongo
	Discovery     config.Discovery
	Share         config.Share
}

func Start(ctx context.Context, config *Config, client discovery.SvcDiscoveryRegistry, server *grpc.Server) error {
	if len(config.Share.ChatAdmin) == 0 {
		return errs.New("share chat admin not configured")
	}
	phoneMode, mailMode, err := resolveVerificationModes(config.RpcConfig.VerifyCode.Phone.Use, config.RpcConfig.VerifyCode.Mail.Use, false, config.RpcConfig.VerifyCode.SuperCode)
	if err != nil {
		return err
	}
	mgocli, err := mongoutil.NewMongoDB(ctx, config.MongodbConfig.Build())
	if err != nil {
		return err
	}
	var srv chatSvr
	config.RpcConfig.VerifyCode.Phone.Use = phoneMode
	config.RpcConfig.VerifyCode.Mail.Use = mailMode
	srv.conf = config.RpcConfig.VerifyCode
	switch config.RpcConfig.VerifyCode.Phone.Use {
	case "ali":
		ali := config.RpcConfig.VerifyCode.Phone.Ali
		srv.SMS, err = sms.NewAli(ali.Endpoint, ali.AccessKeyID, ali.AccessKeySecret, ali.SignName, ali.VerificationCodeTemplateCode)
		if err != nil {
			return err
		}
	}
	if mail := config.RpcConfig.VerifyCode.Mail; mail.Use == constant.VerifyMail {
		srv.Mail = email.NewMail(mail.SMTPAddr, mail.SMTPPort, mail.SenderMail, mail.SenderAuthorizationCode, mail.Title)
	}
	srv.Database, err = database.NewChatDatabase(mgocli)
	if err != nil {
		return err
	}
	srv.e2ee, err = database.NewE2EEDatabase(ctx, mgocli)
	if err != nil {
		return err
	}
	srv.groupKeys, err = chatmodel.NewE2EEGroupKeys(ctx, mgocli.GetDB())
	if err != nil {
		return err
	}
	srv.audit, err = newE2EEAuditKeyring(config.RpcConfig.E2EEAudit)
	if err != nil {
		return err
	}
	redisConfig := config.RedisConfig.Build()
	srv.e2eeCache = cache.ConnectE2EECache(ctx, func(ctx context.Context) (redis.UniversalClient, error) {
		return redisutil.NewRedisClient(ctx, redisConfig)
	}, 5*time.Second)
	limits := config.RpcConfig.LoginLimit
	accountPolicy, ipPolicy := cache.LoginPolicies(limits.AccountMaxFails, limits.IPMaxFails, limits.BaseLockSeconds, limits.MaxLockSeconds, limits.WindowSeconds)
	srv.loginLimit = cache.ConnectLoginLimiter(func(ctx context.Context) (redis.UniversalClient, error) {
		return redisutil.NewRedisClient(ctx, redisConfig)
	}, 5*time.Second, "user", accountPolicy, ipPolicy)
	openIM := config.Share.OpenIM
	srv.e2eeIM = e2eeOpenIM{api: imapi.New(openIM.ApiURL, openIM.Secret, openIM.AdminUserID), url: openIM.ApiURL, admin: openIM.AdminUserID}
	conn, err := client.GetConn(ctx, config.Discovery.RpcService.Admin, grpc.WithTransportCredentials(insecure.NewCredentials()), mw.GrpcClient())
	if err != nil {
		return err
	}
	srv.Admin = chatClient.NewAdminClient(admin.NewAdminClient(conn))
	srv.Code = verifyCode{
		UintTime:   time.Duration(config.RpcConfig.VerifyCode.UintTime) * time.Second,
		MaxCount:   config.RpcConfig.VerifyCode.MaxCount,
		ValidCount: config.RpcConfig.VerifyCode.ValidCount,
		SuperCode:  config.RpcConfig.VerifyCode.SuperCode,
		ValidTime:  time.Duration(config.RpcConfig.VerifyCode.ValidTime) * time.Second,
		Len:        config.RpcConfig.VerifyCode.Len,
	}
	srv.Livekit = rtc.NewLiveKit(config.RpcConfig.LiveKit.Key, config.RpcConfig.LiveKit.Secret, config.RpcConfig.LiveKit.URL)
	srv.AllowRegister = config.RpcConfig.AllowRegister
	srv.superCodeResets = !productionEnv()
	if srv.superCodeResets && (mailMode == constant.VerifySuperCode || phoneMode == constant.VerifySuperCode) {
		log.ZWarn(ctx, "DEPLOY_ENV is not prod: the super code also resets encryption accounts", nil, "DEPLOY_ENV", os.Getenv("DEPLOY_ENV"))
	}
	chat.RegisterChatServer(server, &srv)
	return nil
}

type chatSvr struct {
	chat.UnimplementedChatServer
	conf               config.VerifyCode
	Database           database.ChatDatabaseInterface
	e2ee               database.E2EEDatabaseInterface
	groupKeys          chatdb.E2EEGroupKeyStore
	audit              *e2eeAuditKeyring
	e2eeIM             e2eeOpenIM
	e2eeCache          cache.E2EECache
	e2eeDirectoryLoads singleflight.Group
	Admin              *chatClient.AdminClient
	SMS                sms.SMS
	Mail               email.Mail
	Code               verifyCode
	Livekit            *rtc.LiveKit
	ChatAdminUserID    string
	AllowRegister      bool
	// The super code may reset an account's encryption keys: anywhere but production (DEPLOY_ENV).
	superCodeResets bool
	// loginLimit locks password checks after repeated wrong passwords.
	loginLimit cache.LoginLimiter
}

// productionEnv: DEPLOY_ENV=prod (or production) marks the production deployment, where an encryption
// reset needs a code really sent to the account. Any other deployment, DEPLOY_ENV unset included, is a
// test one (2026-12-16).
func productionEnv() bool {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("DEPLOY_ENV")))
	return env == "prod" || env == "production"
}

func (o *chatSvr) WithAdminUser(ctx context.Context) context.Context {
	return mctx.WithAdminUser(ctx, o.ChatAdminUserID)
}

type verifyCode struct {
	UintTime   time.Duration // sec
	MaxCount   int
	ValidCount int
	SuperCode  string
	ValidTime  time.Duration
	Len        int
}
