package chat

import (
	"context"
	"errors"
	"testing"

	"github.com/openimsdk/tools/errs"
)

func TestPeerAcceptsRefusesBlockedThenNonFriends(t *testing.T) {
	answer := func(v bool) func(context.Context) (bool, error) {
		return func(context.Context) (bool, error) { return v, nil }
	}
	code := func(err error) int {
		var coded errs.CodeError
		if errors.As(err, &coded) {
			return coded.Code()
		}
		return 0
	}
	cases := []struct {
		name            string
		blocked, friend bool
		want            int
	}{
		{"blocked by the peer", true, true, 1302},
		{"blocked wins over not a friend", true, false, 1302},
		{"not the peer's friend", false, false, 1303},
		{"friends", false, true, 0},
	}
	for _, c := range cases {
		if got := code(peerAccepts(context.Background(), "a", "b", answer(c.blocked), answer(c.friend))); got != c.want {
			t.Errorf("%s: code %d, want %d", c.name, got, c.want)
		}
	}
	failing := func(context.Context) (bool, error) { return false, errors.New("im down") }
	if err := peerAccepts(context.Background(), "a", "b", answer(false), failing); err == nil {
		t.Fatal("a failed lookup let the change through")
	}
	// 1302 and 1303 pass through the extras error mapping unchanged.
	if code(extrasError(peerAccepts(context.Background(), "a", "b", answer(false), answer(false)))) != 1303 {
		t.Fatal("extrasError changed 1303")
	}
}
