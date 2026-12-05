package appupdate

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/openimsdk/chat/pkg/common/config"
	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
)

// AssetPath is where the app downloads an asset from, relative to the manifest URL (expo-updates
// resolves it against that), so a manifest signed once works whatever host the app talks to. It has
// no leading slash: chat-api can sit under a path prefix (https://host/chat-api/), which an
// absolute path would drop, sending the app to the site root.
const AssetPath = "assets/"

var (
	channelPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	assetKeyPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	extensionPattern = regexp.MustCompile(`^\.[A-Za-z0-9]{1,16}$`)
)

// ValidPlatform is one of the two platforms expo-updates runs on.
func ValidPlatform(p string) bool { return p == "ios" || p == "android" }

// ValidChannel is a channel name as the app sends it in expo-channel-name.
func ValidChannel(c string) bool { return channelPattern.MatchString(c) }

// ValidRuntimeVersion is a runtime version as the app sends it (a fingerprint hash, normally).
func ValidRuntimeVersion(v string) bool {
	return v != "" && len(v) <= 256 && !strings.ContainsAny(v, "\r\n")
}

// ValidAssetKey is an asset's name in storage: the hex SHA-256 of its content.
func ValidAssetKey(k string) bool { return assetKeyPattern.MatchString(k) }

// HashOfKey is the hash a manifest gives for an asset stored under key: the same SHA-256, in
// unpadded base64url as the protocol wants it.
func HashOfKey(key string) (string, error) {
	raw, err := hex.DecodeString(key)
	if err != nil || len(raw) != sha256.Size {
		return "", errors.New("asset key is not a hex SHA-256")
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

type manifestAsset struct {
	Hash          string `json:"hash"`
	Key           string `json:"key"`
	ContentType   string `json:"contentType"`
	FileExtension string `json:"fileExtension"`
	URL           string `json:"url"`
}

type manifest struct {
	ID             string          `json:"id"`
	CreatedAt      string          `json:"createdAt"`
	RuntimeVersion string          `json:"runtimeVersion"`
	LaunchAsset    *manifestAsset  `json:"launchAsset"`
	Assets         []manifestAsset `json:"assets"`
}

type directive struct {
	Type       string `json:"type"`
	Parameters struct {
		CommitTime string `json:"commitTime"`
	} `json:"parameters"`
}

// Checked is what a registration's body says, once it holds together.
type Checked struct {
	CommitTime time.Time
	AssetKeys  []string // every asset, the launch asset first
}

func checkAsset(a *manifestAsset, launch bool) error {
	if !ValidAssetKey(a.Key) {
		return fmt.Errorf("asset key %q is not a hex SHA-256", a.Key)
	}
	hash, _ := HashOfKey(a.Key)
	if a.Hash != hash {
		return fmt.Errorf("asset %s: hash does not match its key", a.Key)
	}
	if a.URL != AssetPath+a.Key {
		return fmt.Errorf("asset %s: url must be %s%s", a.Key, AssetPath, a.Key)
	}
	if a.ContentType == "" {
		return fmt.Errorf("asset %s: no contentType", a.Key)
	}
	if (!launch || a.FileExtension != "") && !extensionPattern.MatchString(a.FileExtension) {
		return fmt.Errorf("asset %s: fileExtension %q is not like .png", a.Key, a.FileExtension)
	}
	return nil
}

// CheckBody reads a manifest (kind update) or roll-back directive (kind rollback) as it will be
// served, against the entry it is registered as.
func CheckBody(kind, id, runtimeVersion, body string) (*Checked, error) {
	switch kind {
	case admindb.AppUpdateKindUpdate:
		var m manifest
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			return nil, fmt.Errorf("manifest is not JSON: %w", err)
		}
		if m.ID != id {
			return nil, errors.New("manifest id differs from the entry id")
		}
		if m.RuntimeVersion != runtimeVersion {
			return nil, errors.New("manifest runtimeVersion differs from the entry's")
		}
		created, err := time.Parse(time.RFC3339Nano, m.CreatedAt)
		if err != nil {
			return nil, errors.New("manifest createdAt is not an RFC 3339 time")
		}
		if m.LaunchAsset == nil {
			return nil, errors.New("manifest has no launchAsset")
		}
		if err := checkAsset(m.LaunchAsset, true); err != nil {
			return nil, err
		}
		keys := []string{m.LaunchAsset.Key}
		for i := range m.Assets {
			if err := checkAsset(&m.Assets[i], false); err != nil {
				return nil, err
			}
			keys = append(keys, m.Assets[i].Key)
		}
		return &Checked{CommitTime: created, AssetKeys: keys}, nil
	case admindb.AppUpdateKindRollback:
		var d directive
		if err := json.Unmarshal([]byte(body), &d); err != nil {
			return nil, fmt.Errorf("directive is not JSON: %w", err)
		}
		if d.Type != "rollBackToEmbedded" {
			return nil, errors.New(`directive type must be "rollBackToEmbedded"`)
		}
		commit, err := time.Parse(time.RFC3339Nano, d.Parameters.CommitTime)
		if err != nil {
			return nil, errors.New("directive commitTime is not an RFC 3339 time")
		}
		return &Checked{CommitTime: commit}, nil
	default:
		return nil, fmt.Errorf("kind must be %q or %q", admindb.AppUpdateKindUpdate, admindb.AppUpdateKindRollback)
	}
}

// ValidID is a lower-case UUID, as expo-updates reads update IDs.
func ValidID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

// ParseSignature reads an expo-signature value (sig="…", keyid="…", alg="…").
func ParseSignature(header string) (sig []byte, keyID string, err error) {
	fields := map[string]string{}
	for _, item := range strings.Split(header, ",") {
		name, value, ok := strings.Cut(strings.TrimSpace(item), "=")
		if !ok || len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
			return nil, "", errors.New("signature is not sig=\"…\", keyid=\"…\"")
		}
		fields[name] = value[1 : len(value)-1]
	}
	if alg, ok := fields["alg"]; ok && alg != "rsa-v1_5-sha256" {
		return nil, "", errors.New("signature alg must be rsa-v1_5-sha256")
	}
	sig, err = base64.StdEncoding.DecodeString(fields["sig"])
	if err != nil || len(sig) == 0 {
		return nil, "", errors.New("signature sig is not base64")
	}
	return sig, fields["keyid"], nil
}

// Verifier checks signatures against the certificate the app is built with, so the server
// refuses to register what the app would refuse to run. It never signs.
type Verifier struct {
	key   *rsa.PublicKey
	keyID string
}

// OpenVerifier reads the certificate app-update.yml names; nil when none is set (registrations
// are then taken unchecked, the app still checks).
func OpenVerifier(cfg *config.AppUpdate) (*Verifier, error) {
	if cfg.CodeSigning.Certificate == "" {
		return nil, nil
	}
	pemBytes, err := os.ReadFile(cfg.CodeSigning.Certificate)
	if err != nil {
		return nil, err
	}
	keyID := cfg.CodeSigning.KeyID
	if keyID == "" {
		keyID = "main"
	}
	return NewVerifier(pemBytes, keyID)
}

// NewVerifier reads the app's code signing certificate (PEM).
func NewVerifier(certPEM []byte, keyID string) (*Verifier, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("code signing certificate is not a PEM certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("code signing certificate does not hold an RSA key")
	}
	return &Verifier{key: key, keyID: keyID}, nil
}

// Verify says whether header is a valid signature of body.
func (v *Verifier) Verify(body, header string) error {
	sig, keyID, err := ParseSignature(header)
	if err != nil {
		return err
	}
	if v.keyID != "" && keyID != v.keyID {
		return fmt.Errorf("signature keyid %q, the app expects %q", keyID, v.keyID)
	}
	digest := sha256.Sum256([]byte(body))
	if err := rsa.VerifyPKCS1v15(v.key, crypto.SHA256, digest[:], sig); err != nil {
		return errors.New("signature does not verify against the app's certificate")
	}
	return nil
}
