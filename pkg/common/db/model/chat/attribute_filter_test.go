package chat

import (
	"regexp"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
)

func TestNormalUserFilterMatchesKeywordLiterally(t *testing.T) {
	filter := normalUserFilter("(a+)+$.*", nil, 0)
	or, ok := filter["$or"].([]bson.M)
	if !ok || len(or) == 0 {
		t.Fatalf("no $or in %v", filter)
	}
	for _, clause := range or {
		for field, cond := range clause {
			pattern := cond.(bson.M)["$regex"].(string)
			re := regexp.MustCompile(pattern)
			if !re.MatchString("x(a+)+$.*y") || re.MatchString("aaaa") {
				t.Fatalf("%s: keyword was used as a pattern: %q", field, pattern)
			}
		}
	}
}

func TestExactUserFilterHasNoPatterns(t *testing.T) {
	filter := exactUserFilter("13800000000", []string{"banned"}, 0)
	or := filter["$or"].([]bson.M)
	want := map[string]bool{"user_id": true, "account": true, "phone_number": true}
	if len(or) != len(want) {
		t.Fatalf("exact filter fields = %v", or)
	}
	for _, clause := range or {
		for field, value := range clause {
			if !want[field] || value != "13800000000" {
				t.Fatalf("exact filter clause %s=%v", field, value)
			}
		}
	}
	if filter["user_id"] == nil {
		t.Fatal("forbidden accounts are no longer excluded")
	}
}
