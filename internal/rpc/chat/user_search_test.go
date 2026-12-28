package chat

import (
	"context"
	"testing"

	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/common/db/database"
	chatdb "github.com/openimsdk/chat/pkg/common/db/table/chat"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/protocol/sdkws"
	"github.com/openimsdk/tools/db/pagination"
)

// searchDatabase records which kind of user search ran and with what keyword.
type searchDatabase struct {
	database.ChatDatabaseInterface
	fuzzy, exact []string
}

func (d *searchDatabase) Search(_ context.Context, _ int32, keyword string, _ int32, _ pagination.Pagination) (int64, []*chatdb.Attribute, error) {
	d.fuzzy = append(d.fuzzy, keyword)
	return 1, []*chatdb.Attribute{{UserID: "other-2", Account: "other", PhoneNumber: "13800000002", AreaCode: "+86", Email: "o@example.test"}}, nil
}

func (d *searchDatabase) SearchExact(_ context.Context, _ int32, keyword string, _ int32, _ pagination.Pagination) (int64, []*chatdb.Attribute, error) {
	d.exact = append(d.exact, keyword)
	return 1, []*chatdb.Attribute{{UserID: "other-2", Account: "other", PhoneNumber: "13800000002", AreaCode: "+86", Email: "o@example.test"}}, nil
}

func searchActor(userType int) context.Context {
	ctx := context.WithValue(context.Background(), constant.RpcOpUserID, "actor-1")
	if userType == constant.AdminUser {
		return context.WithValue(ctx, constant.RpcOpUserType, []string{"2"})
	}
	return context.WithValue(ctx, constant.RpcOpUserType, []string{"1"})
}

func searchPage() *sdkws.RequestPagination {
	return &sdkws.RequestPagination{PageNumber: 1, ShowNumber: 100}
}

func TestSearchUserFullInfoRequiresKeywordForUsers(t *testing.T) {
	db := &searchDatabase{}
	service := &chatSvr{Database: db}
	for _, keyword := range []string{"", "   "} {
		if _, err := service.SearchUserFullInfo(searchActor(constant.NormalUser), &chatpb.SearchUserFullInfoReq{Keyword: keyword, Pagination: searchPage()}); err == nil {
			t.Fatalf("keyword %q: ordinary user paged through all users", keyword)
		}
	}
	if _, err := service.SearchUserPublicInfo(searchActor(constant.NormalUser), &chatpb.SearchUserPublicInfoReq{Pagination: searchPage()}); err == nil {
		t.Fatal("empty public search by an ordinary user was accepted")
	}
	if len(db.fuzzy) != 0 || len(db.exact) != 0 {
		t.Fatalf("database was searched: fuzzy=%v exact=%v", db.fuzzy, db.exact)
	}
}

func TestSearchUserFullInfoIsExactAndPublicForUsers(t *testing.T) {
	db := &searchDatabase{}
	service := &chatSvr{Database: db}
	resp, err := service.SearchUserFullInfo(searchActor(constant.NormalUser), &chatpb.SearchUserFullInfoReq{Keyword: " other ", Pagination: searchPage()})
	if err != nil {
		t.Fatal(err)
	}
	if len(db.fuzzy) != 0 || len(db.exact) != 1 || db.exact[0] != "other" {
		t.Fatalf("ordinary user search: fuzzy=%v exact=%v; want one exact search", db.fuzzy, db.exact)
	}
	if len(resp.Users) != 1 || resp.Users[0].PhoneNumber != "" || resp.Users[0].AreaCode != "" || resp.Users[0].Email != "" {
		t.Fatalf("search returned private fields: %+v", resp.Users)
	}
	if _, err := service.SearchUserPublicInfo(searchActor(constant.NormalUser), &chatpb.SearchUserPublicInfoReq{Keyword: "other", Pagination: searchPage()}); err != nil {
		t.Fatal(err)
	}
	if len(db.fuzzy) != 0 || len(db.exact) != 2 {
		t.Fatalf("public search by ordinary user was not exact: fuzzy=%v exact=%v", db.fuzzy, db.exact)
	}
}

func TestSearchUserFullInfoAdminKeepsFuzzySearch(t *testing.T) {
	db := &searchDatabase{}
	service := &chatSvr{Database: db}
	resp, err := service.SearchUserFullInfo(searchActor(constant.AdminUser), &chatpb.SearchUserFullInfoReq{Pagination: searchPage()})
	if err != nil {
		t.Fatal(err)
	}
	if len(db.fuzzy) != 1 || len(db.exact) != 0 {
		t.Fatalf("admin search: fuzzy=%v exact=%v", db.fuzzy, db.exact)
	}
	if resp.Users[0].PhoneNumber == "" || resp.Users[0].Email == "" {
		t.Fatalf("admin lost fields: %+v", resp.Users[0])
	}
}
