// Package appupdate is the protocol side of 热更新 and desktop updates: version 1 of the Expo
// Updates protocol (https://docs.expo.dev/technical-specs/expo-updates-1/), which entry a device
// gets, checks of what the release script registers, and the bucket holding assets and desktop
// builds. The entries themselves are kept by the admin RPC (AppUpdate in admin.proto); the chat
// API serves them to the app and the admin API takes them from the release script.
//
// The app runs only what is signed with the release key, which never comes near this server:
// the release machine signs each manifest (or roll-back directive) and registers the exact
// signed bytes. The server picks which of them a device gets and passes them on unchanged, so a
// compromised server can at most hold an update back, never hand out code of its own.
package appupdate

import "net/http"

// DefaultChannel is the channel of an app that does not send expo-channel-name.
const DefaultChannel = "production"

// Candidates is how many of the newest published entries a manifest request looks through for
// one that reaches the device; older ones are never served while this many newer exist.
const Candidates = 20

// MaxAssetBytes bounds one uploaded asset (a Hermes bundle is a few MB).
const MaxAssetBytes = 64 << 20

// ManifestRequest is what expo-updates asks with.
type ManifestRequest struct {
	Platform       string
	RuntimeVersion string
	Channel        string
	DeviceID       string
}

// ParseManifestRequest reads expo-updates' request headers; the error says what is wrong.
func ParseManifestRequest(h http.Header) (ManifestRequest, string) {
	if h.Get("expo-protocol-version") != "1" {
		return ManifestRequest{}, "expo-protocol-version 1 is required"
	}
	r := ManifestRequest{
		Platform:       h.Get("expo-platform"),
		RuntimeVersion: h.Get("expo-runtime-version"),
		Channel:        h.Get("expo-channel-name"),
		DeviceID:       h.Get("EAS-Client-ID"),
	}
	if r.Channel == "" {
		r.Channel = DefaultChannel
	}
	switch {
	case !ValidPlatform(r.Platform):
		return r, "expo-platform must be ios or android"
	case !ValidRuntimeVersion(r.RuntimeVersion):
		return r, "expo-runtime-version is required"
	case !ValidChannel(r.Channel):
		return r, "expo-channel-name is not a channel name"
	}
	return r, ""
}

// ProtocolHeaders are the headers of every manifest response.
func ProtocolHeaders(h http.Header) {
	h.Set("expo-protocol-version", "1")
	h.Set("expo-sfv-version", "0")
	h.Set("Cache-Control", "private, max-age=0")
}
