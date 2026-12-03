package chat

import (
	"encoding/json"
	chatpb "github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/apiresp"
	"testing"
)

func TestE2EEJSONPreservesZeroSequenceAndFalseFlags(t *testing.T) {
	cases := []struct {
		name     string
		data     any
		field    string
		expected any
	}{
		{"first group key version", &chatpb.E2EEKeyGroupStateResp{}, "version", float64(0)},
		{"no rekey needed", &chatpb.E2EEKeyGroupStateResp{}, "rekey", false},
		{"no account keys yet", &chatpb.E2EEKeyAccountGetResp{}, "exists", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := json.Marshal(apiresp.ApiSuccess(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			var response struct {
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal(encoded, &response); err != nil {
				t.Fatal(err)
			}
			value, present := response.Data[tc.field]
			if !present || value != tc.expected {
				t.Fatalf("required JSON field %s lost: %s", tc.field, encoded)
			}
		})
	}
}
