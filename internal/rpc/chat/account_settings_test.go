package chat

import (
	"strings"
	"testing"
	"time"

	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	"github.com/openimsdk/chat/pkg/protocol/chat"
)

func TestCheckFeedback(t *testing.T) {
	ok := &chat.AddFeedbackReq{Content: "  五个字可以  ", Images: []string{"https://x/1.png"}}
	if err := checkFeedback(ok); err != nil {
		t.Fatalf("valid feedback refused: %v", err)
	}
	bad := []*chat.AddFeedbackReq{
		{Content: "四个字啊"},
		{Content: strings.Repeat("长", 501)},
		{Content: "enough text", Images: []string{"https://a", "https://b", "https://c", "https://d"}},
		{Content: "enough text", Images: []string{"file:///etc/passwd"}},
	}
	for i, req := range bad {
		if checkFeedback(req) == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestLoginDevicesSkipsSignedOutPlatforms(t *testing.T) {
	now := time.Now()
	devices := loginDevices([]*chatdb.UserLoginRecord{
		{Platform: "IOS", LoginTime: now.Add(-time.Hour), DeviceID: "phone"},
		{Platform: "Web", LoginTime: now, SignedOut: true},
		{Platform: "OSX", LoginTime: now.Add(-time.Minute)},
		{Platform: "Nope", LoginTime: now},
	})
	if len(devices) != 2 || devices[0].Platform != "OSX" || devices[1].PlatformID != 1 {
		t.Fatalf("devices = %+v", devices)
	}
}
