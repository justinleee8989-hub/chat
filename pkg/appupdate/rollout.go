package appupdate

import (
	"crypto/sha256"
	"encoding/binary"

	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
)

// Bucket is where a device falls, 0 to 99, for one entry. It stays the same for that pair, so
// raising an entry's rollout only adds devices. Salting with the entry's ID means the same
// devices are not always the first to get something new.
func Bucket(updateID, deviceID string) int {
	sum := sha256.Sum256([]byte(updateID + "\x00" + deviceID))
	return int(binary.BigEndian.Uint64(sum[:8]) % 100)
}

// Reaches says whether the entry is served to the device. A request without a device ID only
// gets entries rolled out to everyone.
func Reaches(u *admindb.AppUpdate, deviceID string) bool {
	if u.RolloutPercent >= 100 {
		return true
	}
	if u.RolloutPercent <= 0 || deviceID == "" {
		return false
	}
	return Bucket(u.ID, deviceID) < int(u.RolloutPercent)
}

// Pick is the entry the device gets: the first, newest first, of the published candidates that
// reaches it. Nil means there is nothing to hand out.
func Pick(newestFirst []*admindb.AppUpdate, deviceID string) *admindb.AppUpdate {
	for _, u := range newestFirst {
		if u.Status == admindb.AppUpdateStatusPublished && Reaches(u, deviceID) {
			return u
		}
	}
	return nil
}
