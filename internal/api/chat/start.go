package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	chatmw "github.com/openimsdk/chat/internal/api/mw"
	"github.com/openimsdk/chat/internal/api/util"
	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/imapi"
	"github.com/openimsdk/chat/pkg/common/kdisc"
	disetcd "github.com/openimsdk/chat/pkg/common/kdisc/etcd"
	adminclient "github.com/openimsdk/chat/pkg/protocol/admin"
	chatclient "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/db/redisutil"
	"github.com/openimsdk/tools/discovery/etcd"
	"github.com/openimsdk/tools/errs"
	"github.com/openimsdk/tools/mw"
	"github.com/openimsdk/tools/system/program"
	"github.com/openimsdk/tools/utils/datautil"
	"github.com/openimsdk/tools/utils/runtimeenv"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type Config struct {
	ApiConfig config.API
	Discovery config.Discovery
	Share     config.Share
	Redis     config.Redis
	AppUpdate config.AppUpdate

	ConfigPath string
	RuntimeEnv string
}

func Start(ctx context.Context, index int, cfg *Config) error {
	cfg.RuntimeEnv = runtimeenv.RuntimeEnvironment()

	if len(cfg.Share.ChatAdmin) == 0 {
		return errs.New("share chat admin not configured")
	}
	apiPort, err := datautil.GetElemByIndex(cfg.ApiConfig.Api.Ports, index)
	if err != nil {
		return err
	}
	client, err := kdisc.NewDiscoveryRegister(&cfg.Discovery, cfg.RuntimeEnv, nil)
	if err != nil {
		return err
	}

	chatConn, err := client.GetConn(ctx, cfg.Discovery.RpcService.Chat, grpc.WithTransportCredentials(insecure.NewCredentials()), mw.GrpcClient())
	if err != nil {
		return err
	}
	adminConn, err := client.GetConn(ctx, cfg.Discovery.RpcService.Admin, grpc.WithTransportCredentials(insecure.NewCredentials()), mw.GrpcClient())
	if err != nil {
		return err
	}
	chatClient := chatclient.NewChatClient(chatConn)
	adminClient := adminclient.NewAdminClient(adminConn)
	im := imapi.New(cfg.Share.OpenIM.ApiURL, cfg.Share.OpenIM.Secret, cfg.Share.OpenIM.AdminUserID)
	base := util.Api{
		ImUserID:        cfg.Share.OpenIM.AdminUserID,
		ProxyHeader:     cfg.Share.ProxyHeader,
		ChatAdminUserID: cfg.Share.ChatAdmin[0],
	}
	adminApi := New(chatClient, adminClient, im, &base)
	adminApi.imURL = cfg.Share.OpenIM.ApiURL
	apiRedis, err := redisutil.NewRedisClient(ctx, cfg.Redis.Build())
	if err != nil {
		return err
	}
	adminApi.pairInbox = redisPairInbox{rdb: apiRedis}
	adminApi.pairOffers = redisPairOffers{rdb: apiRedis}
	if regions := openIPRegions(ctx, cfg.ConfigPath, cfg.ApiConfig.IPRegion.V4, cfg.ApiConfig.IPRegion.V6); regions != nil {
		adminApi.places = regions
		defer regions.close()
	}
	adminApi.imTokenGrants = redisIMTokenGrants{rdb: apiRedis}
	go adminApi.deleteDueAccounts(ctx)
	if err := adminApi.initRTC(ctx, cfg.Share.OpenIM.ApiURL); err != nil {
		return err
	}
	if err := adminApi.initAppUpdates(ctx, &cfg.AppUpdate); err != nil {
		return err
	}
	mwApi := chatmw.New(adminClient)
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(gin.Recovery(), mw.CorsHandler(), rtcWebhookOperationID, mw.GinParseOperationID())
	SetChatRoute(engine, adminApi, mwApi)

	var (
		netDone = make(chan struct{}, 1)
		netErr  error
	)
	server := http.Server{Addr: fmt.Sprintf(":%d", apiPort), Handler: engine}
	go func() {
		err = server.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			netErr = errs.WrapMsg(err, fmt.Sprintf("api start err: %s", server.Addr))
			netDone <- struct{}{}
		}
	}()
	if cfg.Discovery.Enable == kdisc.ETCDCONST {
		cm := disetcd.NewConfigManager(client.(*etcd.SvcDiscoveryRegistryImpl).GetClient(),
			[]string{
				config.ChatAPIChatCfgFileName,
				config.DiscoveryConfigFileName,
				config.ShareFileName,
				config.LogConfigFileName,
			},
		)
		cm.Watch(ctx)
	}
	shutdown := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := server.Shutdown(ctx)
		if err != nil {
			return errs.WrapMsg(err, "shutdown err")
		}
		return nil
	}
	disetcd.RegisterShutDown(shutdown)

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM)
	select {
	case <-sigs:
		program.SIGTERMExit()
		if err := shutdown(); err != nil {
			return err
		}
	case <-netDone:
		close(netDone)
		return netErr
	}
	return nil
}

func SetChatRoute(router gin.IRouter, chat *Api, mw *chatmw.MW) {
	account := router.Group("/account")
	account.POST("/code/send", chat.SendVerifyCode)                      // Send verification code
	account.POST("/code/verify", chat.VerifyCode)                        // Verify the verification code
	account.POST("/register", mw.CheckAdminOrNil, chat.RegisterUser)     // Register
	account.POST("/login", chat.Login)                                   // Login
	account.POST("/password/reset", chat.ResetPassword)                  // Forgot password
	account.POST("/password/change", mw.CheckToken, chat.ChangePassword) // Change password
	account.POST("/im_token", mw.CheckToken, chat.IMToken)               // IM token for a login that deferred it (signs out the same platform)

	// A sign-in of an account with encryption starts pending (constant.PendingChatToken): it reaches
	// the routes it needs to be approved and nothing else, until /session/approve.
	approval := router.Group("/e2ee", recoverE2EERequest, mw.CheckApprovalToken, limitE2EERequestBody)
	approval.POST("/device/pair", chat.E2EEDevicePair)
	approval.POST("/device/pair/signal", chat.E2EEDevicePairSignal) // Relay one pairing handshake message
	approval.POST("/device/pair/inbox", chat.E2EEDevicePairInbox)   // Collect pairing replies kept for a device not on OpenIM yet
	approval.POST("/device/find", chat.E2EEDeviceFind)              // Read public device directories
	approval.POST("/device/register", chat.E2EEDeviceRegister)      // Register a signed device
	approval.POST("/key/account/get", chat.E2EEKeyAccountGet)       // Read the caller's account keys and sealed secrets
	approval.POST("/account/reset", chat.E2EEAccountReset)          // Replace lost account keys after a verification code
	approval.POST("/session/approve", chat.E2EESessionApprove)      // A device of the account lets this sign-in in

	e2ee := router.Group("/e2ee", recoverE2EERequest, mw.CheckToken, limitE2EERequestBody)

	e2ee.POST("/report/submit", chat.E2EEReportSubmit)
	e2ee.POST("/device/pair/offer", chat.E2EEDevicePairOffer)   // Who sent a pairing offer: model, address, place
	e2ee.POST("/device/revoke", chat.E2EEDeviceRevoke)          // Record a signed device revocation
	e2ee.POST("/key/account/set", chat.E2EEKeyAccountSet)       // Create or rotate the account encryption key
	e2ee.POST("/key/account/public", chat.E2EEKeyAccountPublic) // Read members' current public account keys
	e2ee.POST("/key/group/put", chat.E2EEKeyGroupPut)           // Store a new group-key version
	e2ee.POST("/key/group/add", chat.E2EEKeyGroupAdd)           // Give members copies of existing versions
	e2ee.POST("/key/group/list", chat.E2EEKeyGroupList)         // Read the caller's group-key copies
	e2ee.POST("/key/group/state", chat.E2EEKeyGroupState)       // Current version, rekey need and members

	user := router.Group("/user", mw.CheckToken)
	user.POST("/update", chat.UpdateUserInfo)                  // Edit personal information
	user.POST("/find/public", chat.FindUserPublicInfo)         // Get user's public information
	user.POST("/find/full", chat.FindUserFullInfo)             // Get all information of the user
	user.POST("/find/contact", chat.FindUserByContact)         // Find a user by their full email or phone number
	user.POST("/self", chat.FindSelfProfile)                   // Get the authenticated user profile
	user.POST("/search/full", chat.SearchUserFullInfo)         // Search user's public information
	user.POST("/search/public", chat.SearchUserPublicInfo)     // Search all information of the user
	user.POST("/rtc/get_token", chat.RTCToken)                 // Get token for video meeting for the user
	user.POST("/feedback", chat.AddFeedback)                   // 意见反馈
	user.POST("/devices", chat.LoginDevices)                   // 设备: where the user is signed in
	user.POST("/devices/sign_out", chat.SignOutDevices)        // 设备: sign platforms out
	user.POST("/delete", chat.DeleteAccount)                   // 注销账号, done after a grace period
	user.POST("/last_seen", chat.LastSeen)                     // 最后在线时间, as far as the user may see
	user.POST("/two_step/set", chat.SetTwoStep)                // 两步验证: turn on or change the extra password
	user.POST("/two_step/disable", chat.DisableTwoStep)        // 两步验证: turn off
	user.POST("/conversation/auto_delete", chat.SetAutoDelete) // 自动删除消息 for a conversation

	router.POST("/rtc/webhook", chat.RTCWebhook)
	user.POST("/rtc/call", chat.RTCCall)
	user.POST("/rtc/voip_token", chat.RTCVoIPToken)
	user.POST("/message/extras", chat.MessageExtras)
	user.POST("/message/history", chat.MessageHistory)
	user.POST("/message/readers", chat.MessageReaders)
	router.POST("/friend/search", mw.CheckToken, chat.SearchFriend)

	router.Group("/applet").POST("/find", mw.CheckToken, chat.FindApplet) // Applet list

	router.Group("/client_config").POST("/get", chat.GetClientConfig) // Get client initialization configuration

	applicationGroup := router.Group("application")
	applicationGroup.POST("/latest_version", chat.LatestApplicationVersion)
	applicationGroup.POST("/page_versions", chat.PageApplicationVersion)

	// 热更新 and desktop updates (app_update.go), without a token.
	appUpdateGroup := router.Group("/app_update")
	appUpdateGroup.GET("/manifest", chat.AppUpdateManifest)
	appUpdateGroup.GET("/assets/:key", chat.AppUpdateAsset)
	appUpdateGroup.POST("/launch", chat.ReportAppUpdateLaunch)
	appUpdateGroup.GET("/desktop/:channel/:file", chat.DesktopUpdateFile)
	appUpdateGroup.HEAD("/desktop/:channel/:file", chat.DesktopUpdateFile)

	router.Group("/callback").POST("/open_im", chat.OpenIMCallback) // Callback
	// OpenIM after-webhooks, secured by the secret in the path (group_read_webhook.go).
	router.POST("/callback/openim_webhook/:secret/:command", chat.OpenIMWebhook)
}
