package appupdate

import (
	"regexp"
	"strings"
)

// Desktop updates: the macOS app updates itself with electron-updater's generic provider, which
// reads <feed>/latest-mac.yml and then the zip it names. The release script uploads the signed
// build and the feed files through the admin API; the app reads them through the chat API. The
// feed is not signed on its own: macOS (Squirrel.Mac) installs a downloaded build only if it is
// signed by the same Developer ID as the running app, and electron-updater checks the sha512 the
// feed gives.

// MaxDesktopBytes bounds one uploaded desktop file (a zipped Electron app is ~150 MB).
const MaxDesktopBytes = 1 << 30

var desktopFileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidDesktopFile says whether a name can be a desktop release file: one path segment, no
// leading dot.
func ValidDesktopFile(name string) bool {
	return desktopFileName.MatchString(name) && !strings.Contains(name, "..")
}

// DesktopFeedFile says whether a release file is part of the feed, which must always be read
// fresh; builds are named by version and can be cached.
func DesktopFeedFile(name string) bool {
	return strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".json")
}

// DesktopContentType is the type a desktop release file is stored and served with.
func DesktopContentType(name string) string {
	switch {
	case strings.HasSuffix(name, ".yml"), strings.HasSuffix(name, ".yaml"):
		return "text/yaml; charset=utf-8"
	case strings.HasSuffix(name, ".json"):
		return "application/json"
	case strings.HasSuffix(name, ".zip"):
		return "application/zip"
	case strings.HasSuffix(name, ".dmg"):
		return "application/x-apple-diskimage"
	}
	return "application/octet-stream"
}
