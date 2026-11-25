package chat

import (
	"testing"
	"time"
)

func TestRoughlySeen(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	cases := map[string]int64{
		"long":     0,
		"recently": ago(2 * time.Hour),
		"week":     ago(5 * 24 * time.Hour),
		"month":    ago(20 * 24 * time.Hour),
	}
	for want, seen := range cases {
		if got := roughlySeen(seen, now); got != want {
			t.Errorf("roughlySeen(%d) = %q, want %q", seen, got, want)
		}
	}
	if got := roughlySeen(ago(40*24*time.Hour), now); got != "long" {
		t.Errorf("40 days ago = %q", got)
	}
}

func TestSinglePeer(t *testing.T) {
	cases := []struct{ id, actor, want string }{
		{"si_alice_bob", "alice", "bob"},
		{"si_alice_bob", "bob", "alice"},
		{"si_alice_bob", "carol", ""},
		{"si_bob_alice", "alice", ""}, // not in order: not a real conversation ID
		{"sg_123", "alice", ""},
		{"si_a_b_c", "a", "b_c"},
		{"si_alice_", "alice", ""},
	}
	for _, c := range cases {
		if got := singlePeer(c.id, c.actor); got != c.want {
			t.Errorf("singlePeer(%q, %q) = %q, want %q", c.id, c.actor, got, c.want)
		}
	}
}
