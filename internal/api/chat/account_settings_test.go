package chat

import (
	"testing"

	constantpb "github.com/openimsdk/protocol/constant"
	"github.com/openimsdk/protocol/sdkws"
)

func TestGroupSuccessor(t *testing.T) {
	member := func(id string, role int32) *sdkws.GroupMemberFullInfo {
		return &sdkws.GroupMemberFullInfo{UserID: id, RoleLevel: role}
	}
	cases := []struct {
		name    string
		members []*sdkws.GroupMemberFullInfo
		want    string
	}{
		{"alone", []*sdkws.GroupMemberFullInfo{member("owner", constantpb.GroupOwner)}, ""},
		{"admin first", []*sdkws.GroupMemberFullInfo{member("owner", constantpb.GroupOwner), member("a", constantpb.GroupOrdinaryUsers), member("b", constantpb.GroupAdmin)}, "b"},
		{"any member", []*sdkws.GroupMemberFullInfo{nil, member("a", constantpb.GroupOrdinaryUsers), member("owner", constantpb.GroupOwner)}, "a"},
	}
	for _, c := range cases {
		if got := groupSuccessor(c.members, "owner"); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
