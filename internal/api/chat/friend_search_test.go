package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	chatconstant "github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/imapi"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/chat/pkg/protocol/common"
	"google.golang.org/grpc"
)

type friendSearchCaller struct {
	imapi.CallerInterface
	asked []string
}

func (f *friendSearchCaller) ImAdminTokenWithDefaultAdmin(context.Context) (string, error) {
	return "admin", nil
}

func (f *friendSearchCaller) FriendUserIDs(_ context.Context, userID string) ([]string, error) {
	f.asked = append(f.asked, userID)
	return nil, nil
}

type friendSearchChatClient struct{ chatpb.ChatClient }

func (friendSearchChatClient) SearchUserInfo(context.Context, *chatpb.SearchUserInfoReq, ...grpc.CallOption) (*chatpb.SearchUserInfoResp, error) {
	return &chatpb.SearchUserInfoResp{}, nil
}

func searchFriendAs(t *testing.T, actor string, userType int, body string) []string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	caller := &friendSearchCaller{}
	api := &Api{chatClient: friendSearchChatClient{}, imApiCaller: caller}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/friend/search", strings.NewReader(body))
	ctx.Set(chatconstant.RpcOpUserID, actor)
	ctx.Set(chatconstant.RpcOpUserType, []string{strconv.Itoa(userType)})
	api.SearchFriend(ctx)
	return caller.asked
}

func TestSearchFriendIgnoresRequestedUserForNormalUsers(t *testing.T) {
	asked := searchFriendAs(t, "actor-1", chatconstant.NormalUser, `{"userID":"victim-2","pagination":{"pageNumber":1,"showNumber":10}}`)
	if len(asked) != 1 || asked[0] != "actor-1" {
		t.Fatalf("friends looked up for %v; want only the token user", asked)
	}
}

func TestSearchFriendDefaultsToTokenUser(t *testing.T) {
	asked := searchFriendAs(t, "actor-1", chatconstant.NormalUser, `{"pagination":{"pageNumber":1,"showNumber":10}}`)
	if len(asked) != 1 || asked[0] != "actor-1" {
		t.Fatalf("friends looked up for %v", asked)
	}
}

func TestSearchFriendAdminMayChooseUser(t *testing.T) {
	asked := searchFriendAs(t, "admin-1", chatconstant.AdminUser, `{"userID":"user-2","pagination":{"pageNumber":1,"showNumber":10}}`)
	if len(asked) != 1 || asked[0] != "user-2" {
		t.Fatalf("admin friends lookup went to %v; want user-2", asked)
	}
}

func TestHideOthersBirthAudience(t *testing.T) {
	users := []*common.UserFullInfo{{UserID: "me", BirthVisibility: 2}, {UserID: "other", BirthVisibility: 1}}
	hideOthersBirthAudience("me", false, users)
	if users[0].BirthVisibility != 2 || users[1].BirthVisibility != 0 {
		t.Fatalf("birth audience after trim: %+v", users)
	}
	users[1].BirthVisibility = 1
	hideOthersBirthAudience("admin", true, users)
	if users[1].BirthVisibility != 1 {
		t.Fatal("admin lost birth audience")
	}
}
