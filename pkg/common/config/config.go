package config

import (
	_ "embed"

	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/db/redisutil"
	"github.com/openimsdk/tools/utils/datautil"
)

var (
	//go:embed version
	Version string
	//go:embed template.xlsx
	ImportTemplate []byte
)

type Share struct {
	OpenIM struct {
		ApiURL               string `mapstructure:"apiURL"`
		Secret               string `mapstructure:"secret"`
		AdminUserID          string `mapstructure:"adminUserID"`
		TokenRefreshInterval int    `mapstructure:"tokenRefreshInterval"`
	} `mapstructure:"openIM"`
	ChatAdmin   []string `mapstructure:"chatAdmin"`
	ProxyHeader string   `mapstructure:"proxyHeader"`
}

// AppUpdate is app-update.yml: over-the-air updates of the app (expo-updates) and the desktop
// app's builds. Off, every update check answers "no update" and the admin routes refuse.
type AppUpdate struct {
	Enable bool `mapstructure:"enable"`
	// Storage is the MinIO (or other S3) bucket holding update assets and desktop builds, a bucket
	// of its own rather than OpenIM's.
	Storage struct {
		Endpoint        string `mapstructure:"endpoint"`
		AccessKeyID     string `mapstructure:"accessKeyID"`
		SecretAccessKey string `mapstructure:"secretAccessKey"`
		Bucket          string `mapstructure:"bucket"`
		Secure          bool   `mapstructure:"secure"`
	} `mapstructure:"storage"`
	// CodeSigning is the app's code signing certificate (a PEM file) and the keyid the app is built
	// with. When set, a registration whose signature the app would reject is refused. The private
	// key never comes here.
	CodeSigning struct {
		Certificate string `mapstructure:"certificate"`
		KeyID       string `mapstructure:"keyID"`
	} `mapstructure:"codeSigning"`
}

type RpcService struct {
	Chat  string `mapstructure:"chat"`
	Admin string `mapstructure:"admin"`
	Bot   string `mapstructure:"bot"`
}

func (r *RpcService) GetServiceNames() []string {
	return []string{
		r.Chat,
		r.Admin,
	}
}

type API struct {
	Api struct {
		ListenIP string `mapstructure:"listenIP"`
		Ports    []int  `mapstructure:"ports"`
	} `mapstructure:"api"`
	// IPRegion names the ip2region data files, relative to the config directory. Empty turns that IP version off.
	IPRegion struct {
		V4 string `mapstructure:"v4"`
		V6 string `mapstructure:"v6"`
	} `mapstructure:"ipRegion"`
}

type APIBot struct {
	Api struct {
		ListenIP string `mapstructure:"listenIP"`
		Ports    []int  `mapstructure:"ports"`
	} `mapstructure:"api"`
}

type Mongo struct {
	URI         string   `mapstructure:"uri"`
	Address     []string `mapstructure:"address"`
	Database    string   `mapstructure:"database"`
	Username    string   `mapstructure:"username"`
	Password    string   `mapstructure:"password"`
	AuthSource  string   `mapstructure:"authSource"`
	MaxPoolSize int      `mapstructure:"maxPoolSize"`
	MaxRetry    int      `mapstructure:"maxRetry"`
}

func (m *Mongo) Build() *mongoutil.Config {
	return &mongoutil.Config{
		Uri:         m.URI,
		Address:     m.Address,
		Database:    m.Database,
		Username:    m.Username,
		Password:    m.Password,
		AuthSource:  m.AuthSource,
		MaxPoolSize: m.MaxPoolSize,
		MaxRetry:    m.MaxRetry,
	}
}

type Redis struct {
	Address        []string `mapstructure:"address"`
	Username       string   `mapstructure:"username"`
	Password       string   `mapstructure:"password"`
	EnablePipeline bool     `mapstructure:"enablePipeline"`
	ClusterMode    bool     `mapstructure:"clusterMode"`
	DB             int      `mapstructure:"db"`
	MaxRetry       int      `mapstructure:"MaxRetry"`
}

func (r *Redis) Build() *redisutil.Config {
	return &redisutil.Config{
		RedisMode: datautil.If(r.ClusterMode, redisutil.ClusterMode, redisutil.StandaloneMode),
		Address:   r.Address,
		Username:  r.Username,
		Password:  r.Password,
		DB:        r.DB,
		MaxRetry:  r.MaxRetry,
	}
}

type Discovery struct {
	Enable     string     `mapstructure:"enable"`
	Etcd       Etcd       `mapstructure:"etcd"`
	Kubernetes Kubernetes `mapstructure:"kubernetes"`
	RpcService RpcService `mapstructure:"rpcService"`
}

type Kubernetes struct {
	Namespace string `mapstructure:"namespace"`
}

type Etcd struct {
	RootDirectory string   `mapstructure:"rootDirectory"`
	Address       []string `mapstructure:"address"`
	Username      string   `mapstructure:"username"`
	Password      string   `mapstructure:"password"`
}

// E2EEAudit holds the audit key pairs that open audit copies of group keys. Temporary: the
// private keys belong in a KMS; only internal/rpc/chat/e2ee_audit.go reads them.
type E2EEAudit struct {
	CurrentVersion int64          `mapstructure:"currentVersion"`
	Keys           []E2EEAuditKey `mapstructure:"keys"`
}

type E2EEAuditKey struct {
	Version int64 `mapstructure:"version"`
	// Base64 of the 32-byte X25519 private key.
	PrivateKey string `mapstructure:"privateKey"`
}

type Chat struct {
	E2EEAudit E2EEAudit `mapstructure:"e2eeAudit"`
	RPC       struct {
		RegisterIP string `mapstructure:"registerIP"`
		ListenIP   string `mapstructure:"listenIP"`
		Ports      []int  `mapstructure:"ports"`
	} `mapstructure:"rpc"`
	VerifyCode VerifyCode `mapstructure:"verifyCode"`
	LiveKit    struct {
		URL    string `mapstructure:"url"`
		Key    string `mapstructure:"key"`
		Secret string `mapstructure:"secret"`
	} `mapstructure:"liveKit"`
	AllowRegister bool       `mapstructure:"allowRegister"`
	LoginLimit    LoginLimit `mapstructure:"loginLimit"`
}

// LoginLimit locks password sign-in after repeated wrong passwords: an account after
// AccountMaxFails failures, an IP after IPMaxFails, first for BaseLockSeconds, doubling with each
// further failure up to MaxLockSeconds; failures are forgotten WindowSeconds after the last one,
// or at once for the account when it signs in. Zero values take the defaults, kept in one place:
// cache.DefaultAccountLoginPolicy and cache.DefaultIPLoginPolicy (pkg/common/db/cache).
type LoginLimit struct {
	AccountMaxFails int `mapstructure:"accountMaxFails"`
	IPMaxFails      int `mapstructure:"ipMaxFails"`
	BaseLockSeconds int `mapstructure:"baseLockSeconds"`
	MaxLockSeconds  int `mapstructure:"maxLockSeconds"`
	WindowSeconds   int `mapstructure:"windowSeconds"`
}

type Bot struct {
	RPC struct {
		RegisterIP string `mapstructure:"registerIP"`
		ListenIP   string `mapstructure:"listenIP"`
		Ports      []int  `mapstructure:"ports"`
	} `mapstructure:"rpc"`
	Timeout int `mapstructure:"timeout"`
}
type VerifyCode struct {
	ValidTime  int    `mapstructure:"validTime"`
	ValidCount int    `mapstructure:"validCount"`
	UintTime   int    `mapstructure:"uintTime"`
	MaxCount   int    `mapstructure:"maxCount"`
	SuperCode  string `mapstructure:"superCode"`
	Len        int    `mapstructure:"len"`
	Phone      struct {
		Use string `mapstructure:"use"`
		Ali struct {
			Endpoint                     string `mapstructure:"endpoint"`
			AccessKeyID                  string `mapstructure:"accessKeyId"`
			AccessKeySecret              string `mapstructure:"accessKeySecret"`
			SignName                     string `mapstructure:"signName"`
			VerificationCodeTemplateCode string `mapstructure:"verificationCodeTemplateCode"`
		} `mapstructure:"ali"`
	} `mapstructure:"phone"`
	Mail struct {
		Use                     string `mapstructure:"use"`
		Title                   string `mapstructure:"title"`
		SenderMail              string `mapstructure:"senderMail"`
		SenderAuthorizationCode string `mapstructure:"senderAuthorizationCode"`
		SMTPAddr                string `mapstructure:"smtpAddr"`
		SMTPPort                int    `mapstructure:"smtpPort"`
	} `mapstructure:"mail"`
}

type Admin struct {
	RPC struct {
		RegisterIP string `mapstructure:"registerIP"`
		ListenIP   string `mapstructure:"listenIP"`
		Ports      []int  `mapstructure:"ports"`
	} `mapstructure:"rpc"`
	TokenPolicy struct {
		Expire int `mapstructure:"expire"`
	} `mapstructure:"tokenPolicy"`
	Secret     string     `mapstructure:"secret"`
	LoginLimit LoginLimit `mapstructure:"loginLimit"`
}

type Log struct {
	StorageLocation     string `mapstructure:"storageLocation"`
	RotationTime        uint   `mapstructure:"rotationTime"`
	RemainRotationCount uint   `mapstructure:"remainRotationCount"`
	RemainLogLevel      int    `mapstructure:"remainLogLevel"`
	IsStdout            bool   `mapstructure:"isStdout"`
	IsJson              bool   `mapstructure:"isJson"`
	IsSimplify          bool   `mapstructure:"isSimplify"`
	WithStack           bool   `mapstructure:"withStack"`
}

type AllConfig struct {
	AdminAPI  API
	ChatAPI   API
	Admin     Admin
	Chat      Chat
	Discovery Discovery
	Log       Log
	Mongo     Mongo
	Redis     Redis
	Share     Share
	AppUpdate AppUpdate
}

func (a *AllConfig) Name2Config(name string) any {
	switch name {
	case ChatAPIAdminCfgFileName:
		return a.AdminAPI
	case ChatAPIChatCfgFileName:
		return a.ChatAPI
	case ChatRPCAdminCfgFileName:
		return a.Admin
	case ChatRPCChatCfgFileName:
		return a.Chat
	case DiscoveryConfigFileName:
		return a.Discovery
	case LogConfigFileName:
		return a.Log
	case MongodbConfigFileName:
		return a.Mongo
	case RedisConfigFileName:
		return a.Redis
	case ShareFileName:
		return a.Share
	case AppUpdateCfgFileName:
		return a.AppUpdate
	default:
		return nil
	}
}

func (a *AllConfig) GetConfigNames() []string {
	return []string{
		ShareFileName,
		RedisConfigFileName,
		DiscoveryConfigFileName,
		MongodbConfigFileName,
		LogConfigFileName,
		ChatAPIAdminCfgFileName,
		ChatAPIChatCfgFileName,
		ChatRPCAdminCfgFileName,
		ChatRPCChatCfgFileName,
		AppUpdateCfgFileName,
	}
}
