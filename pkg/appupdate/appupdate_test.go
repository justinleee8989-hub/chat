package appupdate

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
)

func TestBucketIsStableAndSpread(t *testing.T) {
	if Bucket("u1", "device") != Bucket("u1", "device") {
		t.Fatal("bucket changed between calls")
	}
	counts := make([]int, 10)
	for i := 0; i < 10000; i++ {
		counts[Bucket("u1", "device-"+string(rune('a'+i%26))+strings.Repeat("x", i%7)+string(rune(i)))/10]++
	}
	for decile, n := range counts {
		if n < 700 || n > 1300 {
			t.Fatalf("decile %d has %d of 10000 devices", decile, n)
		}
	}
}

func TestReachesGrowsWithRollout(t *testing.T) {
	u := &admindb.AppUpdate{ID: "u1", RolloutPercent: 10}
	var in []string
	for i := 0; i < 1000; i++ {
		d := "d" + string(rune(i))
		if Reaches(u, d) {
			in = append(in, d)
		}
	}
	if len(in) < 50 || len(in) > 150 {
		t.Fatalf("10%% rollout reached %d of 1000", len(in))
	}
	u.RolloutPercent = 50
	for _, d := range in {
		if !Reaches(u, d) {
			t.Fatal("a device in the 10% rollout fell out at 50%")
		}
	}
	if Reaches(&admindb.AppUpdate{ID: "u1", RolloutPercent: 99}, "") {
		t.Fatal("a request without device ID got a partial rollout")
	}
	if !Reaches(&admindb.AppUpdate{ID: "u1", RolloutPercent: 100}, "") {
		t.Fatal("a full rollout missed a request without device ID")
	}
}

func TestPickFallsBackToOlderForDevicesOutsideRollout(t *testing.T) {
	newer := &admindb.AppUpdate{ID: "new", Status: admindb.AppUpdateStatusPublished, RolloutPercent: 30}
	older := &admindb.AppUpdate{ID: "old", Status: admindb.AppUpdateStatusPublished, RolloutPercent: 100}
	paused := &admindb.AppUpdate{ID: "paused", Status: admindb.AppUpdateStatusPaused, RolloutPercent: 100}
	list := []*admindb.AppUpdate{paused, newer, older}
	var hit, miss string
	for i := 0; i < 1000 && (hit == "" || miss == ""); i++ {
		d := "dev" + string(rune(i))
		if Bucket("new", d) < 30 {
			hit = d
		} else {
			miss = d
		}
	}
	if got := Pick(list, hit); got != newer {
		t.Fatalf("device in rollout got %v", got)
	}
	if got := Pick(list, miss); got != older {
		t.Fatalf("device outside rollout got %v", got)
	}
	if Pick([]*admindb.AppUpdate{paused, {ID: "d", Status: admindb.AppUpdateStatusDraft, RolloutPercent: 100}}, hit) != nil {
		t.Fatal("served a paused or draft entry")
	}
}

func sha(content string) (key, hash string) {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:]), base64.RawURLEncoding.EncodeToString(sum[:])
}

func testManifest(id string) string {
	bundleKey, bundleHash := sha("bundle")
	pngKey, pngHash := sha("png")
	m := map[string]any{
		"id": id, "createdAt": "2026-11-27T08:00:00.000Z", "runtimeVersion": "fp1", "metadata": map[string]any{}, "extra": map[string]any{},
		"launchAsset": map[string]any{"hash": bundleHash, "key": bundleKey, "contentType": "application/javascript", "url": AssetPath + bundleKey},
		"assets":      []any{map[string]any{"hash": pngHash, "key": pngKey, "contentType": "image/png", "fileExtension": ".png", "url": AssetPath + pngKey}},
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func TestCheckBody(t *testing.T) {
	id := "6f1f3b1e-3c3a-4c62-9b0e-2b8f7a7e0d11"
	got, err := CheckBody(admindb.AppUpdateKindUpdate, id, "fp1", testManifest(id))
	if err != nil {
		t.Fatal(err)
	}
	bundleKey, _ := sha("bundle")
	if len(got.AssetKeys) != 2 || got.AssetKeys[0] != bundleKey || !got.CommitTime.Equal(time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected %+v", got)
	}
	bad := []struct{ name, kind, id, rv, body string }{
		{"other id", admindb.AppUpdateKindUpdate, "00000000-0000-0000-0000-000000000000", "fp1", testManifest(id)},
		{"other runtime", admindb.AppUpdateKindUpdate, id, "fp2", testManifest(id)},
		{"hash not of key", admindb.AppUpdateKindUpdate, id, "fp1", strings.Replace(testManifest(id), `"hash":"`, `"hash":"x`, 1)},
		{"absolute url", admindb.AppUpdateKindUpdate, id, "fp1", strings.Replace(testManifest(id), `"url":"assets/`, `"url":"https://evil.example/assets/`, 1)},
		{"root path", admindb.AppUpdateKindUpdate, id, "fp1", strings.Replace(testManifest(id), `"url":"assets/`, `"url":"/app_update/assets/`, 1)},
		{"no extension", admindb.AppUpdateKindUpdate, id, "fp1", strings.Replace(testManifest(id), `".png"`, `"png"`, 1)},
		{"bad directive", admindb.AppUpdateKindRollback, id, "fp1", `{"type":"noUpdateAvailable"}`},
		{"unknown kind", "other", id, "fp1", `{}`},
	}
	for _, c := range bad {
		if _, err := CheckBody(c.kind, c.id, c.rv, c.body); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
	d, err := CheckBody(admindb.AppUpdateKindRollback, id, "fp1", `{"type":"rollBackToEmbedded","parameters":{"commitTime":"2026-11-27T09:00:00.000Z"}}`)
	if err != nil || d.CommitTime.Hour() != 9 {
		t.Fatalf("directive: %v %+v", err, d)
	}
}

func testCert(t *testing.T) (*rsa.PrivateKey, []byte) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func sign(t *testing.T, key *rsa.PrivateKey, body, keyID string) string {
	digest := sha256.Sum256([]byte(body))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return `sig="` + base64.StdEncoding.EncodeToString(sig) + `", keyid="` + keyID + `", alg="rsa-v1_5-sha256"`
}

func TestVerifier(t *testing.T) {
	key, cert := testCert(t)
	other, _ := testCert(t)
	v, err := NewVerifier(cert, "main")
	if err != nil {
		t.Fatal(err)
	}
	body := testManifest("6f1f3b1e-3c3a-4c62-9b0e-2b8f7a7e0d11")
	if err := v.Verify(body, sign(t, key, body, "main")); err != nil {
		t.Fatalf("good signature: %v", err)
	}
	if v.Verify(body+" ", sign(t, key, body, "main")) == nil {
		t.Fatal("changed body verified")
	}
	if v.Verify(body, sign(t, other, body, "main")) == nil {
		t.Fatal("another key's signature verified")
	}
	if v.Verify(body, sign(t, key, body, "other")) == nil {
		t.Fatal("another keyid verified")
	}
	if v.Verify(body, "garbage") == nil {
		t.Fatal("garbage verified")
	}
}

func readParts(t *testing.T, contentType string, body []byte) map[string]*multipart.Part {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatal(err)
	}
	r := multipart.NewReader(strings.NewReader(string(body)), params["boundary"])
	parts := map[string]*multipart.Part{}
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			return parts
		}
		if err != nil {
			t.Fatal(err)
		}
		content, _ := io.ReadAll(p)
		p.Header.Set("X-Body", string(content))
		parts[p.FormName()] = p
	}
}

func TestResponsePassesSignedBytesUnchanged(t *testing.T) {
	body := testManifest("6f1f3b1e-3c3a-4c62-9b0e-2b8f7a7e0d11")
	ct, out, err := Response(admindb.AppUpdateKindUpdate, body, `sig="AA==", keyid="main"`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "\r\nexpo-signature: ") {
		t.Fatal("expo-signature is not written in lower case, which iOS needs")
	}
	parts := readParts(t, ct, out)
	if parts["manifest"].Header.Get("X-Body") != body || parts["manifest"].Header.Get("expo-signature") != `sig="AA==", keyid="main"` {
		t.Fatal("manifest part changed")
	}
	if parts["extensions"] == nil || parts["directive"] != nil {
		t.Fatal("wrong parts for a manifest")
	}
	ct, out, _ = Response(admindb.AppUpdateKindRollback, `{"type":"rollBackToEmbedded"}`, `sig="AA=="`)
	parts = readParts(t, ct, out)
	if parts["directive"] == nil || parts["manifest"] != nil || parts["directive"].Header.Get("expo-signature") == "" {
		t.Fatal("wrong parts for a directive")
	}
}

func TestManifestRequestHeaders(t *testing.T) {
	header := func(values map[string]string) http.Header {
		h := http.Header{}
		for k, v := range values {
			h.Set(k, v)
		}
		return h
	}
	ok := map[string]string{"expo-protocol-version": "1", "expo-platform": "ios", "expo-runtime-version": "fp1", "expo-channel-name": "qa", "EAS-Client-ID": "d1"}
	if r, bad := ParseManifestRequest(header(ok)); bad != "" || r != (ManifestRequest{Platform: "ios", RuntimeVersion: "fp1", Channel: "qa", DeviceID: "d1"}) {
		t.Fatalf("good request: %+v %q", r, bad)
	}
	for _, drop := range []string{"expo-protocol-version", "expo-platform", "expo-runtime-version"} {
		h := header(ok)
		h.Del(drop)
		if _, bad := ParseManifestRequest(h); bad == "" {
			t.Errorf("without %s: accepted", drop)
		}
	}
	h := header(ok)
	h.Del("expo-channel-name")
	if r, _ := ParseManifestRequest(h); r.Channel != DefaultChannel {
		t.Errorf("no channel: %q", r.Channel)
	}
	h.Set("expo-channel-name", "Prod/../x")
	if _, bad := ParseManifestRequest(h); bad == "" {
		t.Error("bad channel accepted")
	}
}

func TestDesktopFileNames(t *testing.T) {
	for _, ok := range []string{"latest-mac.yml", "XIM-1.0.1-arm64-mac.zip", "XIM-1.0.1-arm64-mac.zip.blockmap"} {
		if !ValidDesktopFile(ok) {
			t.Errorf("%s refused", ok)
		}
	}
	for _, bad := range []string{"", ".env", "../x", "a/b", "a..b", "a b", strings.Repeat("a", 129)} {
		if ValidDesktopFile(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
