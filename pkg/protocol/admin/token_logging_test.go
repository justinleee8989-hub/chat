package admin

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestTokenFormattingDoesNotExposeCredentialsOrMutateProtocol(t *testing.T) {
	marker := "sensitive-token-fixture"
	for _, value := range []interface {
		proto.Message
		Format() any
	}{
		&CreateTokenResp{Token: marker},
		&ParseTokenReq{Token: marker},
		&GetUserTokenResp{TokensMap: map[string]int32{marker: 1}},
	} {
		before, err := proto.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(before, []byte(marker)) {
			t.Fatal("missing sensitive protocol fixture")
		}
		for _, formatted := range []string{fmt.Sprint(value), fmt.Sprint(value.Format())} {
			if strings.Contains(formatted, marker) || !strings.Contains(formatted, "{redacted}") {
				t.Fatalf("unsafe token formatter for %T", value)
			}
		}
		after, err := proto.Marshal(value)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("logging mutated authentication payload")
		}
	}
	for _, value := range []interface{ Format() any }{(*CreateTokenResp)(nil), (*ParseTokenReq)(nil), (*GetUserTokenResp)(nil)} {
		if !strings.HasSuffix(fmt.Sprint(value), "<nil>") || !strings.HasSuffix(fmt.Sprint(value.Format()), "<nil>") {
			t.Fatalf("typed nil token message is not safe: %T", value)
		}
	}
}
